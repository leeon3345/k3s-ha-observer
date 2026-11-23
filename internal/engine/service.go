package engine

import (
	"fmt"
	"sort"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// Service judgment: ADR-006 D1 (per-point consecutive results, freshness),
// D2 (UP / Suspected / DOWN and the short-restart rule), D3 (cause),
// D4 (latency WARN), D4-1 (error rate) and D7 (linking).

// pointKey is one judging point: one Agent's view of one target. ADR-006 D1
// counts consecutive results per point, so this is the unit the streaks live
// on.
type pointKey struct {
	Agent  string
	Target string
}

// pointState is what one point remembers.
type pointState struct {
	// LastAppliedAt is the Step time that applied the newest result. It is
	// the Hub clock: freshness and every streak are measured on it, never on
	// the Agent's observed_at (ADR-006 D1).
	LastAppliedAt time.Time
	HasResult     bool

	// Availability: a round is one connect result plus, if the connection
	// came up, one health result (ADR-006 D2 "실패" is either of them).
	FailStreak     int
	OKStreak       int
	LastOutcome    string
	LastStage      string
	LastHTTPStatus int
	LastFailureAt  time.Time
	LastOKAt       time.Time

	// Latency (ADR-006 D4). SlowStreak counts consecutive rounds in which
	// some measured duration was over the open threshold, FastStreak
	// consecutive rounds in which every measured duration was under the
	// close threshold. A round between the two advances neither: that gap is
	// the hysteresis of the ADR-006 D6 table.
	SlowStreak     int
	FastStreak     int
	LastConnectMS  float64
	LastHealthMS   float64
	LastBusinessMS float64

	// Business call, the ADR-006 D3 dependency evidence. Only frontend has
	// one (ADR-002 D8).
	BizFailStreak int
	BizOKStreak   int
	BizOutcome    string
	HasBiz        bool

	// Window holds the availability results of the error-rate window
	// (ADR-006 D4-1): connect and health only, never the business call.
	Window []resultMark
}

// resultMark is one result in the error-rate window.
type resultMark struct {
	At   time.Time
	Fail bool
}

// serviceState is what one service remembers between evaluations.
type serviceState struct {
	State ServiceState
	// FirstFailureAt is the first failing result of the current outage, the
	// incident's 장애 시각; FirstOKAfterFailAt is the first normal result
	// after it, the 복구 시각 (ADR-006 D2, D6).
	FirstFailureAt     time.Time
	LastFailureAt      time.Time
	FirstOKAfterFailAt time.Time
	LastOKAt           time.Time
	// RestartEvidenceAt and RestartEvidenceKind hold the newest Kubernetes
	// restart evidence for the ADR-006 D2 short-restart rule;
	// RestartReported says the "재시작 관측" observer event was already
	// emitted for it.
	RestartEvidenceAt   time.Time
	RestartEvidenceKind string
	RestartReported     bool
	// PodUIDs is the previous Pod set of this service, to notice replacement.
	PodUIDs []string
}

// podState is the previous Kubernetes state of one Pod, to notice a restart.
type podState struct {
	RestartCount int
	Ready        bool
}

// ServiceView is the per-service state for the dashboard and TASK-012.
type ServiceView struct {
	Service            string
	State              ServiceState
	FirstFailureAt     time.Time
	FirstOKAfterFailAt time.Time
	LastOKAt           time.Time
}

// Services returns the per-service state, sorted by name.
func (s State) Services() []ServiceView {
	names := make([]string, 0, len(s.services))
	for n := range s.services {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make([]ServiceView, 0, len(names))
	for _, n := range names {
		ss := s.services[n]
		out = append(out, ServiceView{
			Service:            n,
			State:              ss.State,
			FirstFailureAt:     ss.FirstFailureAt,
			FirstOKAfterFailAt: ss.FirstOKAfterFailAt,
			LastOKAt:           ss.LastOKAt,
		})
	}
	return out
}

// Service returns one service's state.
func (s State) Service(name string) (ServiceView, bool) {
	ss, ok := s.services[name]
	if !ok {
		return ServiceView{}, false
	}
	return ServiceView{
		Service:            name,
		State:              ss.State,
		FirstFailureAt:     ss.FirstFailureAt,
		FirstOKAfterFailAt: ss.FirstOKAfterFailAt,
		LastOKAt:           ss.LastOKAt,
	}, true
}

// serviceName maps a target ID to the service it probes.
func (ec *evalCtx) serviceName(target string) string {
	if t, ok := ec.targets[target]; ok && t.Service != "" {
		return t.Service
	}
	if s, ok := ec.st.serviceOf[target]; ok && s != "" {
		return s
	}
	return target
}

// freshPoint returns a point's state if it currently counts. ADR-006 D1 calls
// a point "결과 없음" when its newest result is older than the freshness
// window or when its Agent is Suspected or Unreachable, and an empty point is
// not a failure.
func (ec *evalCtx) freshPoint(agent, target string) (pointState, bool) {
	ps, ok := ec.st.points[pointKey{Agent: agent, Target: target}]
	if !ok || !ps.HasResult {
		return pointState{}, false
	}
	if ec.now.Sub(ps.LastAppliedAt) > ec.cfg.ResultFreshness {
		return pointState{}, false
	}
	if ag, ok := ec.st.agents[agent]; ok && ag.Phase != AgentHealthy {
		return pointState{}, false
	}
	return ps, true
}

// applyProbes records one batch's probe results. Results of the same target
// in one batch are one round: a connect result, the health result if the
// connection came up, and the business call if this batch carried one
// (wire probe.go, ADR-002 D1).
func (ec *evalCtx) applyProbes(agent string, results []ProbeResult) {
	type round struct {
		connect  *ProbeResult
		health   *ProbeResult
		business *ProbeResult
	}
	rounds := map[string]*round{}
	var order []string
	for i := range results {
		r := results[i]
		if r.TargetID == "" {
			continue
		}
		rd, ok := rounds[r.TargetID]
		if !ok {
			rd = &round{}
			rounds[r.TargetID] = rd
			order = append(order, r.TargetID)
		}
		switch r.Kind {
		case wire.ProbeKindConnect:
			rd.connect = &r
		case wire.ProbeKindHealth:
			rd.health = &r
		case wire.ProbeKindBusiness:
			rd.business = &r
		}
	}
	sort.Strings(order)

	for _, target := range order {
		rd := rounds[target]
		key := pointKey{Agent: agent, Target: target}
		ps := ec.st.points[key]
		svc := ec.serviceName(target)
		ss := ec.st.services[svc]

		if rd.connect != nil || rd.health != nil {
			fail, outcome, stage, status := availabilityOutcome(rd.connect, rd.health)
			if fail {
				ps.FailStreak++
				ps.OKStreak = 0
				ps.LastFailureAt = ec.now
				if ss.FirstFailureAt.IsZero() {
					ss.FirstFailureAt = ec.now
				}
				ss.LastFailureAt = ec.now
				ss.FirstOKAfterFailAt = time.Time{}
			} else {
				ps.OKStreak++
				ps.FailStreak = 0
				ps.LastOKAt = ec.now
				if ss.FirstOKAfterFailAt.IsZero() {
					ss.FirstOKAfterFailAt = ec.now
				}
				ss.LastOKAt = ec.now
			}
			ps.LastOutcome = outcome
			ps.LastStage = stage
			ps.LastHTTPStatus = status
			ps.Window = append(ps.Window, resultMark{At: ec.now, Fail: fail})
			ps.HasResult = true
			ps.LastAppliedAt = ec.now
		}

		if rd.business != nil {
			ps.HasBiz = true
			ps.BizOutcome = rd.business.Outcome
			if businessFailed(*rd.business) {
				ps.BizFailStreak++
				ps.BizOKStreak = 0
			} else {
				ps.BizOKStreak++
				ps.BizFailStreak = 0
			}
			ps.HasResult = true
			ps.LastAppliedAt = ec.now
		}

		ec.applyLatency(&ps, rd.connect, rd.health, rd.business)
		ps.Window = pruneWindow(ps.Window, ec.now.Add(-ec.cfg.ErrorRateWindow))
		ec.st.points[key] = ps
		ec.st.services[svc] = ss
	}
}

// availabilityOutcome reads one round as one availability result. A failed
// connection is reported alone, so a missing health result after a successful
// connect is not a failure (wire probe.go).
func availabilityOutcome(connect, health *ProbeResult) (fail bool, outcome, stage string, status int) {
	if connect != nil && !connect.ok() {
		return true, connect.Outcome, wire.ProbeKindConnect, connect.HTTPStatus
	}
	if health != nil && !health.ok() {
		return true, health.Outcome, wire.ProbeKindHealth, health.HTTPStatus
	}
	if health != nil {
		return false, wire.ProbeOutcomeOK, wire.ProbeKindHealth, health.HTTPStatus
	}
	return false, wire.ProbeOutcomeOK, wire.ProbeKindConnect, 0
}

// businessFailed reports whether a business call counts as a dependency
// failure: ADR-006 D3 names a 5xx or a timeout. A 4xx is recorded but is not
// a dependency failure — it is the call being wrong, not the dependency.
func businessFailed(r ProbeResult) bool {
	switch r.Outcome {
	case wire.ProbeOutcomeOK:
		return false
	case wire.ProbeOutcomeHTTPStatus:
		return r.HTTPStatus >= 500
	default:
		return true
	}
}

// applyLatency advances the latency streaks of ADR-006 D4. Only a successful
// measurement is read: a timed-out probe is a failure, already counted by
// D2, and reading its deadline as a response time would report the same
// outage twice.
func (ec *evalCtx) applyLatency(ps *pointState, connect, health, business *ProbeResult) {
	cfg := ec.cfg
	measured, slow, fast := false, false, true
	check := func(r *ProbeResult, baseline time.Duration, store *float64) {
		if r == nil || !r.ok() {
			return
		}
		measured = true
		*store = r.DurationMS
		if r.DurationMS >= openThresholdMS(baseline, cfg) {
			slow = true
		}
		if r.DurationMS >= closeThresholdMS(baseline, cfg) {
			fast = false
		}
	}
	check(connect, cfg.BaselineConnect, &ps.LastConnectMS)
	check(health, cfg.BaselineHealth, &ps.LastHealthMS)
	check(business, cfg.BaselineBusiness, &ps.LastBusinessMS)
	if !measured {
		return
	}
	switch {
	case slow:
		ps.SlowStreak++
		ps.FastStreak = 0
	case fast:
		ps.SlowStreak = 0
		ps.FastStreak++
	default:
		ps.SlowStreak = 0
		ps.FastStreak = 0
	}
}

// openThresholdMS is the ADR-006 D4 open condition: at least the multiple of
// the baseline AND at least the baseline plus the minimum increase. Both have
// to hold, so the threshold is the larger of the two.
func openThresholdMS(baseline time.Duration, cfg Config) float64 {
	a := msOf(baseline) * cfg.LatencyMultiple
	b := msOf(baseline + cfg.LatencyMinIncrease)
	if a > b {
		return a
	}
	return b
}

// closeThresholdMS is the ADR-006 D6 close condition: under the close
// multiple OR under the baseline plus the close increase. Either suffices, so
// the threshold is again the larger.
func closeThresholdMS(baseline time.Duration, cfg Config) float64 {
	a := msOf(baseline) * cfg.LatencyCloseMultiple
	b := msOf(baseline + cfg.LatencyCloseIncrease)
	if a > b {
		return a
	}
	return b
}

func msOf(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

func pruneWindow(window []resultMark, cutoff time.Time) []resultMark {
	i := 0
	for i < len(window) && window[i].At.Before(cutoff) {
		i++
	}
	if i == 0 {
		return window
	}
	return append([]resultMark(nil), window[i:]...)
}

// applyK8s diffs the Pod cache against the previous one to find the ADR-006 D2
// short-restart evidence, and keeps the per-Pod state bounded to the Pods the
// cache still has.
func (ec *evalCtx) applyK8s() {
	if !ec.in.K8s.Ready {
		return
	}
	pods := make(map[string]podState, len(ec.in.K8s.Pods))
	// Pods in UID order, so two Steps with the same snapshot diff it the same
	// way.
	list := append([]PodInfo(nil), ec.in.K8s.Pods...)
	sort.Slice(list, func(a, b int) bool { return list[a].UID < list[b].UID })

	evidence := map[string]string{}
	for _, p := range list {
		if p.UID == "" {
			continue
		}
		cur := podState{RestartCount: p.RestartCount, Ready: p.Ready}
		pods[p.UID] = cur
		prev, known := ec.st.pods[p.UID]
		if !known || p.Service == "" {
			continue
		}
		switch {
		case p.RestartCount > prev.RestartCount:
			evidence[p.Service] = "restart_count"
		case prev.Ready && !p.Ready:
			if _, ok := evidence[p.Service]; !ok {
				evidence[p.Service] = "pod_not_ready"
			}
		}
	}
	ec.st.pods = pods

	// Pod replacement: the service's Pod UID set changed (ADR-006 D2).
	services := make([]string, 0, len(ec.servicePods))
	for svc := range ec.servicePods {
		services = append(services, svc)
	}
	sort.Strings(services)
	for _, svc := range services {
		uids := make([]string, 0, len(ec.servicePods[svc]))
		for _, p := range ec.servicePods[svc] {
			if p.UID != "" {
				uids = append(uids, p.UID)
			}
		}
		sort.Strings(uids)
		ss := ec.st.services[svc]
		if len(ss.PodUIDs) > 0 && !equalStrings(ss.PodUIDs, uids) {
			if _, ok := evidence[svc]; !ok {
				evidence[svc] = "pod_replaced"
			}
		}
		ss.PodUIDs = uids
		ec.st.services[svc] = ss
	}

	kinds := make([]string, 0, len(evidence))
	for svc := range evidence {
		kinds = append(kinds, svc)
	}
	sort.Strings(kinds)
	for _, svc := range kinds {
		ss := ec.st.services[svc]
		ss.RestartEvidenceAt = ec.now
		ss.RestartEvidenceKind = evidence[svc]
		ss.RestartReported = false
		ec.st.services[svc] = ss
	}
}

// evaluateServices runs the service rules once, in service-name order.
func (ec *evalCtx) evaluateServices() {
	ec.expireStale()
	ec.unreachable = 0
	for _, id := range ec.agentIDs {
		if ag, ok := ec.st.agents[id]; ok && ag.Phase != AgentHealthy {
			ec.unreachable++
		}
	}
	services := ec.serviceNames()
	for _, svc := range services {
		ec.evaluateAvailability(svc)
	}
	for _, svc := range services {
		ec.evaluateLatency(svc)
	}
	for _, svc := range services {
		ec.evaluateDependency(svc)
	}
	ec.linkNodes()
}

// serviceNames lists every service the engine has to evaluate: the ones the
// target list names, the ones it already holds state for, and the ones with
// an open incident, so a service whose target disappears is still closed out.
func (ec *evalCtx) serviceNames() []string {
	seen := map[string]bool{}
	var out []string
	add := func(s string) {
		if s == "" || seen[s] {
			return
		}
		seen[s] = true
		out = append(out, s)
	}
	for _, id := range ec.targetOrder {
		add(ec.serviceName(id))
	}
	for svc := range ec.st.services {
		add(svc)
	}
	for key := range ec.st.incidents {
		switch key.Kind {
		case KindAvailability, KindLatency, KindDependency:
			add(key.Target)
		}
	}
	sort.Strings(out)
	return out
}

// expireStale zeroes the consecutive counts of every point that no longer has
// a fresh result (ADR-006 D1), so an old failure count cannot be read as a
// current one.
func (ec *evalCtx) expireStale() {
	keys := make([]pointKey, 0, len(ec.st.points))
	for k := range ec.st.points {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(a, b int) bool {
		if keys[a].Agent != keys[b].Agent {
			return keys[a].Agent < keys[b].Agent
		}
		return keys[a].Target < keys[b].Target
	})
	for _, k := range keys {
		if _, ok := ec.freshPoint(k.Agent, k.Target); ok {
			continue
		}
		ps := ec.st.points[k]
		ps.FailStreak = 0
		ps.OKStreak = 0
		ps.SlowStreak = 0
		ps.FastStreak = 0
		ps.BizFailStreak = 0
		ps.BizOKStreak = 0
		ps.Window = pruneWindow(ps.Window, ec.now.Add(-ec.cfg.ErrorRateWindow))
		ec.st.points[k] = ps
	}
}

// pointVerdict is one Agent's current view of one service.
type pointVerdict struct {
	Agent   string
	Fresh   bool
	Failing bool
	Outcome string
	Stage   string
	Status  int
	Streak  int
	At      time.Time
	// ErrorRate is the failure ratio of this point's error-rate window.
	ErrorRate  float64
	Results    int
	Slow       bool
	Fast       bool
	ConnectMS  float64
	HealthMS   float64
	BusinessMS float64
	HasBiz     bool
	BizFailing bool
	BizOK      bool
	BizOutcome string
}

// verdicts collects every Agent's view of one service, in agent_id order. A
// service with more than one target is failing from an Agent if any of its
// targets is: the ADR counts points, and a point is an Agent.
func (ec *evalCtx) verdicts(service string) []pointVerdict {
	targets := ec.targetsOfService(service)
	out := make([]pointVerdict, 0, len(ec.agentIDs))
	for _, agent := range ec.agentIDs {
		v := pointVerdict{Agent: agent}
		for _, target := range targets {
			ps, ok := ec.freshPoint(agent, target)
			if !ok {
				continue
			}
			v.Fresh = true
			if ps.LastAppliedAt.After(v.At) {
				v.At = ps.LastAppliedAt
			}
			if ps.FailStreak >= ec.cfg.FailStreak && !v.Failing {
				v.Failing = true
				v.Outcome = ps.LastOutcome
				v.Stage = ps.LastStage
				v.Status = ps.LastHTTPStatus
				v.Streak = ps.FailStreak
			}
			if !v.Failing {
				v.Outcome = ps.LastOutcome
				v.Stage = ps.LastStage
				v.Streak = ps.OKStreak
			}
			fails, total := windowCounts(ps.Window, ec.now.Add(-ec.cfg.ErrorRateWindow))
			v.Results += total
			if total > 0 {
				v.ErrorRate = float64(fails) / float64(total)
			}
			if ps.SlowStreak >= ec.cfg.LatencyStreak {
				v.Slow = true
			}
			if ps.FastStreak >= 1 {
				v.Fast = true
			}
			v.ConnectMS, v.HealthMS, v.BusinessMS = ps.LastConnectMS, ps.LastHealthMS, ps.LastBusinessMS
			if ps.HasBiz {
				v.HasBiz = true
				v.BizOutcome = ps.BizOutcome
				if ps.BizFailStreak >= ec.cfg.FailStreak {
					v.BizFailing = true
				}
				if ps.BizOKStreak >= 1 {
					v.BizOK = true
				}
			}
		}
		if v.Slow && v.Fast {
			v.Fast = false
		}
		out = append(out, v)
	}
	return out
}

func windowCounts(window []resultMark, cutoff time.Time) (fails, total int) {
	for _, m := range window {
		if m.At.Before(cutoff) {
			continue
		}
		total++
		if m.Fail {
			fails++
		}
	}
	return fails, total
}

// evaluateAvailability is the ADR-006 D2 verdict, the D4-1 error-rate step and
// the D6 open and close rules for the availability incident.
func (ec *evalCtx) evaluateAvailability(service string) {
	cfg := ec.cfg
	vs := ec.verdicts(service)
	resultPoints, failingPoints, highRate, lowRate := 0, 0, 0, 0
	for _, v := range vs {
		if !v.Fresh {
			continue
		}
		resultPoints++
		if v.Failing {
			failingPoints++
		}
		if v.Results > 0 {
			if v.ErrorRate >= cfg.ErrorRateOpen {
				highRate++
			}
			if v.ErrorRate < cfg.ErrorRateClose {
				lowRate++
			}
		}
	}

	state := ServiceUP
	switch {
	case failingPoints >= cfg.DownPoints && ec.unreachable < 2:
		state = ServiceDOWN
	case failingPoints >= 1:
		// One failing point, or two or more while two Agents are out: either
		// way ADR-006 D2 stops at Suspected.
		state = ServiceSuspected
	}

	ss := ec.st.services[service]
	if ss.State == "" {
		ss.State = ServiceUP
	}
	if ss.State != state {
		ec.emit(Event{
			Type:   EventStateTransition,
			Kind:   KindService,
			Target: service,
			From:   string(ss.State),
			To:     string(state),
			Detail: fmt.Sprintf("%d of %d points failing (%d agents not healthy)", failingPoints, resultPoints, ec.unreachable),
		})
		ss.State = state
	}
	ec.st.services[service] = ss

	short, shortKind := ec.shortRestart(service)
	key := IncidentKey{Target: service, Kind: KindAvailability}

	switch {
	case state == ServiceDOWN:
		ec.openOrUpdate(key, SeverityDown, ec.classifyCause(vs, failingPoints),
			ss.FirstFailureAt, ec.availabilityEvidence(service, "ADR-006 D2 DOWN", vs, failingPoints, resultPoints))
	case state == ServiceSuspected:
		ec.openOrUpdate(key, SeveritySuspected, ec.classifyCause(vs, failingPoints),
			ss.FirstFailureAt, ec.availabilityEvidence(service, "ADR-006 D2 Suspected", vs, failingPoints, resultPoints))
	case short:
		// ADR-006 D2 short-restart rule: one failing result plus Kubernetes
		// evidence within ten seconds either way opens a DOWN incident even
		// though no point reached two consecutive failures.
		ev := ec.availabilityEvidence(service, "ADR-006 D2 단기 재시작", vs, failingPoints, resultPoints)
		ev.Note = joinNotes([]string{ev.Note, "k8s evidence: " + shortKind})
		ec.openOrUpdate(key, SeverityDown, CauseShortRestart, ss.FirstFailureAt, ev)
		ss = ec.st.services[service]
		ss.RestartReported = true
		ec.st.services[service] = ss
	case highRate >= cfg.DownPoints:
		// ADR-006 D4-1: an error rate over the threshold at two points is the
		// lowest step of the availability incident, not an incident of its
		// own, so a dead service does not open two. On an incident that is
		// already open the error rate "그 Incident의 근거로만 붙는다": it
		// lowers the severity but does not rewrite the classification, so an
		// outage stays labelled with its cause while the window empties.
		class := CauseErrorRate
		if _, open := ec.st.incidents[key]; open {
			class = ""
		}
		ec.openOrUpdate(key, SeverityWarn, class,
			ss.FirstFailureAt, ec.availabilityEvidence(service, "ADR-006 D4-1 오류율 WARN", vs, failingPoints, resultPoints))
	default:
		inc, open := ec.st.incidents[key]
		if !open {
			// Nothing open and nothing wrong: forget the outage times so the
			// next incident records its own.
			if ss.FirstFailureAt.IsZero() {
				break
			}
			ss.FirstFailureAt = time.Time{}
			ec.st.services[service] = ss
			break
		}
		closeAfter := cfg.CloseEvaluations
		ready := lowRate >= cfg.DownPoints
		if inc.Class == CauseShortRestart {
			// ADR-006 D2 (2026-11-23 wording): the short-restart incident
			// closes on one evaluation of the D6 close rule, so it does not
			// wait out the two evaluations of the D6 hysteresis. It still
			// waits for the error rate, because ADR-006 D4-1 keeps the
			// incident open and demoted while its own failures are still in
			// the one-minute window; what that delays is the confirmation
			// time, not the recovery time, which is the first normal result.
			closeAfter = 1
		}
		if !ready {
			ec.holdOpen(key)
			break
		}
		ec.closing(key, closeAfter, ss.FirstOKAfterFailAt,
			ec.availabilityEvidence(service, "ADR-006 D6 close", vs, failingPoints, resultPoints))
	}

	// A restart nobody's probe noticed is an observer event, never an
	// incident (ADR-006 D2).
	ss = ec.st.services[service]
	if !ss.RestartEvidenceAt.IsZero() && !ss.RestartReported &&
		ec.now.After(ss.RestartEvidenceAt.Add(cfg.RestartWindow)) {
		if ss.LastFailureAt.IsZero() ||
			absDuration(ss.LastFailureAt.Sub(ss.RestartEvidenceAt)) > cfg.RestartWindow {
			ec.emit(Event{
				Type:   EventObserver,
				Kind:   KindService,
				Target: service,
				Reason: ObserverRestartObserved,
				Detail: fmt.Sprintf("%s observed, no failing probe within %s (availability impact unconfirmed)",
					ss.RestartEvidenceKind, cfg.RestartWindow),
			})
		}
		ss.RestartReported = true
		ec.st.services[service] = ss
	}
}

// shortRestart reports whether the ADR-006 D2 short-restart rule holds right
// now: a failing probe result and Kubernetes restart evidence within the
// window of each other, with the window still open.
func (ec *evalCtx) shortRestart(service string) (bool, string) {
	ss := ec.st.services[service]
	if ss.RestartEvidenceAt.IsZero() || ss.LastFailureAt.IsZero() {
		return false, ""
	}
	w := ec.cfg.RestartWindow
	if absDuration(ss.LastFailureAt.Sub(ss.RestartEvidenceAt)) > w {
		return false, ""
	}
	newest := ss.RestartEvidenceAt
	if ss.LastFailureAt.After(newest) {
		newest = ss.LastFailureAt
	}
	if ec.now.Sub(newest) > w {
		return false, ""
	}
	return true, ss.RestartEvidenceKind
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// Cause classifications of ADR-006 D3.
const (
	CauseProcessStoppedOrNoBackend = "process_stopped_or_no_backend"
	CausePathBlockedOrUnresponsive = "path_blocked_or_host_unresponsive"
	CauseUnresponsive              = "unresponsive"
	CauseSelfReportedUnhealthy     = "self_reported_unhealthy"
	CauseDependencySuspected       = "dependency_suspected"
	CauseShortRestart              = "short_restart"
	CauseErrorRate                 = "error_rate"
	CauseUnknown                   = "unknown"
	// CausePathSuspectedPrefix is put in front of a classification when only
	// one point failed: the problem may be that one path (ADR-006 D3).
	CausePathSuspectedPrefix = "path_suspected:"
)

// causeOrder breaks a tie between equally common classifications, so the same
// results always produce the same cause.
var causeOrder = []string{
	CauseProcessStoppedOrNoBackend,
	CausePathBlockedOrUnresponsive,
	CauseUnresponsive,
	CauseSelfReportedUnhealthy,
	CauseUnknown,
}

// classifyCause is the ADR-006 D3 table, applied to the majority of the
// failing points.
func (ec *evalCtx) classifyCause(vs []pointVerdict, failingPoints int) string {
	counts := map[string]int{}
	for _, v := range vs {
		if !v.Fresh || !v.Failing {
			continue
		}
		counts[causeOf(v.Stage, v.Outcome)]++
	}
	best, bestN := CauseUnknown, 0
	for _, cause := range causeOrder {
		if counts[cause] > bestN {
			best, bestN = cause, counts[cause]
		}
	}
	if bestN == 0 {
		return CauseUnknown
	}
	if failingPoints == 1 {
		return CausePathSuspectedPrefix + best
	}
	return best
}

func causeOf(stage, outcome string) string {
	switch stage {
	case wire.ProbeKindConnect:
		switch outcome {
		case wire.ProbeOutcomeRefused, wire.ProbeOutcomeReset:
			// ADR-006 D3: a refusal is a stopped process or a Service with no
			// ready backend behind it. The Pod Ready state goes in the
			// evidence so the two can be told apart.
			return CauseProcessStoppedOrNoBackend
		case wire.ProbeOutcomeTimeout:
			return CausePathBlockedOrUnresponsive
		}
	case wire.ProbeKindHealth:
		switch outcome {
		case wire.ProbeOutcomeTimeout:
			return CauseUnresponsive
		case wire.ProbeOutcomeNotServing, wire.ProbeOutcomeHTTPStatus:
			return CauseSelfReportedUnhealthy
		case wire.ProbeOutcomeReset:
			return CauseProcessStoppedOrNoBackend
		}
	}
	return CauseUnknown
}

// availabilityEvidence builds the ADR-006 D6 evidence for an availability
// judgment.
func (ec *evalCtx) availabilityEvidence(service, rule string, vs []pointVerdict, failingPoints, resultPoints int) Evidence {
	cfg := ec.cfg
	ev := Evidence{
		Rule: rule,
		Threshold: fmt.Sprintf("DOWN: %d points x %d consecutive failures; error rate open %.0f%% close %.0f%%",
			cfg.DownPoints, cfg.FailStreak, cfg.ErrorRateOpen*100, cfg.ErrorRateClose*100),
		Actual: fmt.Sprintf("%d of %d points failing", failingPoints, resultPoints),
	}
	var notes []string
	if ec.unreachable >= 2 {
		notes = append(notes, fmt.Sprintf("%d agents not healthy: verdict capped at Suspected", ec.unreachable))
	}
	for _, v := range vs {
		if !v.Fresh {
			continue
		}
		if v.At.After(ev.ResultAt) {
			ev.ResultAt = v.At
		}
		outcome := v.Outcome
		if v.Status != 0 {
			outcome = fmt.Sprintf("%s/%d", outcome, v.Status)
		}
		if v.Results > 0 {
			outcome = fmt.Sprintf("%s (error rate %.0f%% of %d)", outcome, v.ErrorRate*100, v.Results)
		}
		ev.Points = append(ev.Points, PointResult{
			Agent:   v.Agent,
			Outcome: outcome,
			Streak:  v.Streak,
			At:      v.At,
		})
	}
	ev.K8s = ec.serviceK8s(service)
	ev.Note = joinNotes(notes)
	return ev
}

// serviceK8s is the related Kubernetes state ADR-006 D6 requires in the
// evidence, and what ADR-006 D3 needs to tell a refused connection from a
// Service with no ready backend.
func (ec *evalCtx) serviceK8s(service string) []string {
	pods := append([]PodInfo(nil), ec.servicePods[service]...)
	sort.Slice(pods, func(a, b int) bool { return pods[a].Name < pods[b].Name })
	var out []string
	if !ec.in.K8s.Ready {
		return []string{"k8s cache not ready"}
	}
	if ec.in.K8s.Stale {
		out = append(out, fmt.Sprintf("k8s cache stale (age %s)", ec.in.K8s.Age))
	}
	ready := 0
	for _, p := range pods {
		if p.Ready {
			ready++
		}
		out = append(out, fmt.Sprintf("pod %s/%s node=%s ready=%t restarts=%d uid=%s",
			p.Namespace, p.Name, p.Node, p.Ready, p.RestartCount, p.UID))
	}
	if len(pods) > 0 {
		out = append(out, fmt.Sprintf("ready backends %d of %d", ready, len(pods)))
	}
	return out
}

// evaluateLatency is the ADR-006 D4 latency WARN and its D6 close rule.
func (ec *evalCtx) evaluateLatency(service string) {
	cfg := ec.cfg
	vs := ec.verdicts(service)
	slow, fast, resultPoints := 0, 0, 0
	for _, v := range vs {
		if !v.Fresh {
			continue
		}
		resultPoints++
		if v.Slow {
			slow++
		}
		if v.Fast {
			fast++
		}
	}
	key := IncidentKey{Target: service, Kind: KindLatency}
	ev := ec.latencyEvidence(service, vs, slow, resultPoints)
	switch {
	case slow >= cfg.DownPoints:
		ec.openOrUpdate(key, SeverityWarn, CauseLatency, time.Time{}, ev)
	case fast >= cfg.DownPoints:
		ec.closing(key, cfg.CloseEvaluations, time.Time{}, ev)
	default:
		// One slow point only is "경로 지연 의심": evidence, not a verdict
		// (ADR-006 D4).
		ec.holdOpen(key)
	}
}

// CauseLatency is the classification of a latency incident. The baseline is
// the configured initial value in this build.
const CauseLatency = "latency"

func (ec *evalCtx) latencyEvidence(service string, vs []pointVerdict, slow, resultPoints int) Evidence {
	cfg := ec.cfg
	ev := Evidence{
		Rule: "ADR-006 D4 지연 WARN",
		Threshold: fmt.Sprintf("x%.0f and +%s over baseline (connect %s, health %s, business %s); %d points x %d consecutive",
			cfg.LatencyMultiple, cfg.LatencyMinIncrease, cfg.BaselineConnect, cfg.BaselineHealth, cfg.BaselineBusiness,
			cfg.DownPoints, cfg.LatencyStreak),
		Actual: fmt.Sprintf("%d of %d points slow", slow, resultPoints),
		// ADR-006 D4 learns the baseline from the last ten minutes of normal
		// values and keeps it in the database. TASK-009 implements the
		// configured initial values only; the learned baseline is stage 3
		// (requirements-analysis 5.1), so every latency judgment says which
		// baseline it used.
		Note: "baseline source: configured initial value (기준선 초기값)",
	}
	for _, v := range vs {
		if !v.Fresh {
			continue
		}
		if v.At.After(ev.ResultAt) {
			ev.ResultAt = v.At
		}
		value := v.HealthMS
		if v.BusinessMS > value {
			value = v.BusinessMS
		}
		if v.ConnectMS > value {
			value = v.ConnectMS
		}
		outcome := "within baseline"
		if v.Slow {
			outcome = "slow"
		}
		ev.Points = append(ev.Points, PointResult{
			Agent:   v.Agent,
			Outcome: fmt.Sprintf("%s (connect %.1fms health %.1fms business %.1fms)", outcome, v.ConnectMS, v.HealthMS, v.BusinessMS),
			ValueMS: value,
			At:      v.At,
		})
	}
	return ev
}

// evaluateDependency is the ADR-006 D3 dependency classification for the
// service that carries the business call, plus the D7 rule that keeps one
// downstream outage from being counted as two incidents.
func (ec *evalCtx) evaluateDependency(service string) {
	cfg := ec.cfg
	target, ok := ec.businessTarget(service)
	if !ok {
		return
	}
	vs := ec.verdicts(service)
	healthOK, bizFail, bizOK := 0, 0, 0
	for _, v := range vs {
		if !v.Fresh {
			continue
		}
		if !v.Failing {
			healthOK++
		}
		if !v.HasBiz {
			continue
		}
		if v.BizFailing {
			bizFail++
		}
		if v.BizOK {
			bizOK++
		}
	}
	key := IncidentKey{Target: service, Kind: KindDependency}

	// ADR-006 D7: if a related service already has an open availability
	// incident, the downstream outage is that incident. Mark the frontend as
	// affected there and absorb a dependency incident that opened first.
	if absorber, akey, ok := ec.openRelated(target); ok {
		if !containsString(absorber.DependencyOf, service) {
			absorber.DependencyOf = append(absorber.DependencyOf, service)
			sort.Strings(absorber.DependencyOf)
			ec.st.incidents[akey] = absorber
			ec.emit(Event{
				Type:       EventIncidentUpdated,
				Kind:       akey.Kind,
				Target:     akey.Target,
				IncidentID: absorber.ID,
				To:         string(absorber.Severity),
				Reason:     absorber.Class,
				Detail:     "affects " + service + " (dependency)",
			})
		}
		if dep, open := ec.st.incidents[key]; open {
			dep.AbsorbedBy = absorber.ID
			ec.st.incidents[key] = dep
			ev := ec.dependencyEvidence(service, target, vs, bizFail)
			ev.Note = joinNotes([]string{ev.Note, "absorbed by " + absorber.ID + " (" + akey.Target + ")"})
			ec.closing(key, 1, ec.now, ev)
		}
		return
	}

	switch {
	case healthOK >= cfg.DownPoints && bizFail >= cfg.DownPoints:
		ec.openOrUpdate(key, SeverityWarn, CauseDependencySuspected, time.Time{},
			ec.dependencyEvidence(service, target, vs, bizFail))
	case bizOK >= cfg.DownPoints:
		ec.closing(key, cfg.CloseEvaluations, time.Time{}, ec.dependencyEvidence(service, target, vs, bizFail))
	default:
		ec.holdOpen(key)
	}
}

// businessTarget returns the target entry of a service that carries the
// home-page business call (ADR-002 D8).
func (ec *evalCtx) businessTarget(service string) (TargetInfo, bool) {
	for _, id := range ec.targetOrder {
		if ec.serviceName(id) != service {
			continue
		}
		if t := ec.targets[id]; t.Business {
			return t, true
		}
	}
	return TargetInfo{}, false
}

// openRelated returns the open availability incident of a related service, if
// there is one (ADR-006 D7).
func (ec *evalCtx) openRelated(target TargetInfo) (Incident, IncidentKey, bool) {
	related := append([]string(nil), target.Related...)
	sort.Strings(related)
	for _, svc := range related {
		key := IncidentKey{Target: svc, Kind: KindAvailability}
		inc, ok := ec.st.incidents[key]
		if !ok {
			continue
		}
		if inc.Severity == SeverityDown || inc.Severity == SeveritySuspected {
			return inc, key, true
		}
	}
	return Incident{}, IncidentKey{}, false
}

func (ec *evalCtx) dependencyEvidence(service string, target TargetInfo, vs []pointVerdict, bizFail int) Evidence {
	related := append([]string(nil), target.Related...)
	sort.Strings(related)
	ev := Evidence{
		Rule:      "ADR-006 D3 의존 구간 장애 의심",
		Threshold: fmt.Sprintf("health ok at %d+ points and business call failing %d consecutive at %d+ points", ec.cfg.DownPoints, ec.cfg.FailStreak, ec.cfg.DownPoints),
		Actual:    fmt.Sprintf("business call failing at %d points", bizFail),
		// ADR-006 D3: which hop actually broke is only named by an observed
		// conntrack edge (ADR-011); without one these stay candidates.
		Note: "related services (candidates): " + joinList(related),
	}
	for _, v := range vs {
		if !v.Fresh || !v.HasBiz {
			continue
		}
		if v.At.After(ev.ResultAt) {
			ev.ResultAt = v.At
		}
		ev.Points = append(ev.Points, PointResult{
			Agent:   v.Agent,
			Outcome: "business " + v.BizOutcome,
			ValueMS: v.BusinessMS,
			At:      v.At,
		})
	}
	for _, svc := range related {
		ev.K8s = append(ev.K8s, ec.serviceK8s(svc)...)
	}
	return ev
}

// linkNodes is the ADR-006 D7 node-to-service link. It runs after the service
// rules so an availability incident that opened in this same evaluation is
// linked too, and it links in both directions of time: a service incident
// that opened before the node went Unreachable gets the link as soon as the
// node incident exists.
func (ec *evalCtx) linkNodes() {
	nodeKeys := make([]IncidentKey, 0, len(ec.st.incidents))
	for k := range ec.st.incidents {
		if k.Kind == KindNode {
			nodeKeys = append(nodeKeys, k)
		}
	}
	sort.Slice(nodeKeys, func(a, b int) bool { return nodeKeys[a].Target < nodeKeys[b].Target })
	for _, nk := range nodeKeys {
		node := ec.st.incidents[nk]
		for _, svc := range ec.st.nodeServices[node.ID] {
			sk := IncidentKey{Target: svc, Kind: KindAvailability}
			inc, ok := ec.st.incidents[sk]
			if !ok || inc.NodeIncidentID == node.ID {
				continue
			}
			inc.NodeIncidentID = node.ID
			ec.st.incidents[sk] = inc
			if !containsString(node.AffectedServices, svc) {
				node.AffectedServices = append(node.AffectedServices, svc)
				sort.Strings(node.AffectedServices)
				ec.st.incidents[nk] = node
			}
			ec.emit(Event{
				Type:       EventIncidentUpdated,
				Kind:       sk.Kind,
				Target:     svc,
				IncidentID: inc.ID,
				To:         string(inc.Severity),
				Reason:     inc.Class,
				Detail:     "cause candidate: node failure (" + node.ID + ", node " + nk.Target + ")",
			})
		}
	}
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func joinList(list []string) string {
	if len(list) == 0 {
		return "(none)"
	}
	out := ""
	for i, s := range list {
		if i > 0 {
			out += ", "
		}
		out += s
	}
	return out
}
