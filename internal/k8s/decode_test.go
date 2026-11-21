package k8s

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// AC3 fixes the ADR-004 "Security & Permission Impact" rule in a test: the
// Hub reads every Namespace's Pod definitions, and those may carry plaintext
// `env` values, so the decoding types have no field that could hold one and
// no field that could retain a response verbatim.

// forbiddenNames are the field and JSON tag names that would bring secret
// material, or a whole response, into the Hub. `data` and `stringData` belong
// to Secret and ConfigMap, which ADR-004 D3 does not read at all.
var forbiddenNames = []string{
	"env",
	"envfrom",
	"envvar",
	"valuefrom",
	"secret",
	"secretkeyref",
	"configmap",
	"configmapkeyref",
	"stringdata",
	"data",
	"command",
	"args",
	"volume",
	"volumemounts",
	"imagepullsecrets",
	"annotations",
	"managedfields",
}

// TestDecodedTypesHoldNoSecretFields walks the three list types and every
// type reachable from them.
func TestDecodedTypesHoldNoSecretFields(t *testing.T) {
	roots := []any{PodList{}, ServiceList{}, NodeList{}}
	for _, root := range roots {
		rt := reflect.TypeOf(root)
		seen := make(map[reflect.Type]bool)
		walk(t, rt, rt.Name(), seen)
	}
}

func walk(t *testing.T, rt reflect.Type, path string, seen map[reflect.Type]bool) {
	t.Helper()
	for rt.Kind() == reflect.Pointer || rt.Kind() == reflect.Slice || rt.Kind() == reflect.Array {
		rt = rt.Elem()
	}
	switch rt.Kind() {
	case reflect.Interface:
		// An any field could hold a decoded object of any shape, which is the
		// "do not retain the raw response" rule of ADR-004 D1 broken.
		t.Errorf("%s is an interface field; a decoding type may not hold an arbitrary value", path)
		return
	case reflect.Map:
		// Only map[string]string is allowed: labels and the resource
		// quantities. map[string]any would be the raw response again.
		if rt.Key().Kind() != reflect.String || rt.Elem().Kind() != reflect.String {
			t.Errorf("%s is a %s; only map[string]string is allowed", path, rt)
		}
		return
	case reflect.Struct:
	default:
		return
	}
	if seen[rt] {
		return
	}
	seen[rt] = true

	for i := 0; i < rt.NumField(); i++ {
		f := rt.Field(i)
		tag := strings.Split(f.Tag.Get("json"), ",")[0]
		for _, bad := range forbiddenNames {
			if strings.EqualFold(f.Name, bad) || strings.EqualFold(tag, bad) {
				t.Errorf("%s.%s (json %q) is a forbidden field: ADR-004 Security keeps %q out of the Hub",
					path, f.Name, tag, bad)
			}
		}
		if f.Type == reflect.TypeOf(json.RawMessage{}) {
			t.Errorf("%s.%s is a json.RawMessage; the raw response is not retained (ADR-004 D1)", path, f.Name)
			continue
		}
		walk(t, f.Type, path+"."+f.Name, seen)
	}
}

// TestDecodingDropsEnvAndSecrets is the same rule checked through the decoder
// rather than through the types: a Pod carrying plaintext env values, an env
// reference to a Secret, mounted Secret volumes and annotations decodes to a
// value that holds none of it.
func TestDecodingDropsEnvAndSecrets(t *testing.T) {
	const secret = "pa55word-in-the-clear"
	body := `{"items":[{"metadata":{"name":"risky","namespace":"other","uid":"aaaa-bbbb",
      "labels":{"app":"risky"},
      "annotations":{"kubectl.kubernetes.io/last-applied-configuration":"{\"env\":\"` + secret + `\"}"}},
     "spec":{"nodeName":"master-1","serviceAccountName":"risky",
      "imagePullSecrets":[{"name":"registry-creds"}],
      "volumes":[{"name":"creds","secret":{"secretName":"db-password"}}],
      "containers":[{"name":"server",
        "command":["/bin/sh","-c","echo ` + secret + `"],
        "args":["--password=` + secret + `"],
        "env":[{"name":"DB_PASSWORD","value":"` + secret + `"},
               {"name":"API_KEY","valueFrom":{"secretKeyRef":{"name":"api","key":"token"}}}],
        "envFrom":[{"secretRef":{"name":"everything"}}],
        "volumeMounts":[{"name":"creds","mountPath":"/creds"}],
        "ports":[{"name":"http","containerPort":8080,"protocol":"TCP"}],
        "resources":{"limits":{"cpu":"200m","memory":"128Mi"}},
        "readinessProbe":{"httpGet":{"path":"/healthz","port":"http"}}}]},
     "status":{"phase":"Running","podIP":"10.42.0.99","podIPs":[{"ip":"10.42.0.99"}],
      "conditions":[{"type":"Ready","status":"True"}]}}]}`

	var list PodList
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(list.Items) != 1 {
		t.Fatalf("decoded %d pods, want 1", len(list.Items))
	}

	// Everything the Hub does need is still there.
	p := list.Items[0]
	if p.Metadata.Name != "risky" || p.Status.PodIP != "10.42.0.99" {
		t.Errorf("decoded Pod = %+v, want the name and IP read", p.Metadata)
	}
	if n, ok := p.ContainerPortNumber("http"); !ok || n != 8080 {
		t.Errorf("container port http = %d/%v, want 8080", n, ok)
	}
	if limit, ok := p.ContainerLimit("server", "memory"); !ok || limit != "128Mi" {
		t.Errorf("memory limit = %q/%v, want 128Mi", limit, ok)
	}

	// Nothing the Hub must not keep survived the decode. Re-encoding the
	// decoded value is the whole of what the Hub can ever hand on: its log,
	// its storage and its diagnostic API all write out these structs.
	again, err := json.Marshal(list)
	if err != nil {
		t.Fatalf("re-encode: %v", err)
	}
	encoded := string(again)
	for _, unwanted := range []string{secret, "DB_PASSWORD", "API_KEY", "secretKeyRef",
		"registry-creds", "db-password", "everything", "last-applied-configuration"} {
		if strings.Contains(encoded, unwanted) {
			t.Errorf("the decoded Pod still carries %q:\n%s", unwanted, encoded)
		}
	}
}

// TestIntOrString covers the two forms a targetPort or a probe port arrives
// in, plus the absent case, which means "same as the Service port".
func TestIntOrString(t *testing.T) {
	for _, tc := range []struct {
		in    string
		isInt bool
		num   int
		str   string
		empty bool
	}{
		{in: `8080`, isInt: true, num: 8080},
		{in: `"http"`, str: "http"},
		{in: `"8080"`, isInt: true, num: 8080},
		{in: `null`, empty: true},
		{in: `0`, isInt: true, num: 0},
	} {
		t.Run(tc.in, func(t *testing.T) {
			var got IntOrString
			if err := json.Unmarshal([]byte(tc.in), &got); err != nil {
				t.Fatalf("decode %s: %v", tc.in, err)
			}
			if got.IsInt != tc.isInt || got.Int != tc.num || got.Str != tc.str {
				t.Errorf("decoded %s to %+v, want IsInt=%v Int=%d Str=%q",
					tc.in, got, tc.isInt, tc.num, tc.str)
			}
			if got.Empty() != tc.empty {
				t.Errorf("Empty() = %v, want %v", got.Empty(), tc.empty)
			}
		})
	}

	var bad IntOrString
	if err := json.Unmarshal([]byte(`{"port":80}`), &bad); err == nil {
		t.Error("an object was accepted as a port")
	}
}

// TestUnknownFieldsAreIgnored is what makes the field list of ADR-004 D3 safe
// to narrow: an API version that adds or renames anything else changes
// nothing here.
func TestUnknownFieldsAreIgnored(t *testing.T) {
	body := `{"items":[{"metadata":{"name":"a","namespace":"b","uid":"c",
      "generateName":"a-","finalizers":["x"],"somethingNew":{"deep":[1,2,3]}},
     "spec":{"nodeName":"n","brandNewField":true},
     "status":{"phase":"Running","podIP":"10.0.0.1","newCondition":"yes"}}]}`
	var list PodList
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if list.Items[0].Spec.NodeName != "n" {
		t.Errorf("nodeName = %q, want n", list.Items[0].Spec.NodeName)
	}
}
