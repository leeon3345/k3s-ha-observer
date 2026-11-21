package probe

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/leeon3345/k3s-ha-observer/internal/wire"
)

// The gRPC Health Checking Protocol, implemented on net/http's unencrypted
// HTTP/2 rather than with a gRPC library (ADR-002 D1, Task Q1). A health
// check is one unary call, so what is needed is the method path, the length
// prefixed message framing, and the two fields of the two messages. Pulling
// in google.golang.org/grpc for that would add a dependency tree to the Agent
// for one call, and this Task may not add one without being asked (Task Q1).
const (
	// grpcHealthPath is the fully qualified method as a path, which is how
	// gRPC puts a method on HTTP/2.
	grpcHealthPath = "/grpc.health.v1.Health/Check"
	// grpcContentType is the one gRPC over HTTP/2 uses. The proto suffix is
	// left off, which servers read as proto.
	grpcContentType = "application/grpc"
)

// Serving statuses of grpc.health.v1.HealthCheckResponse. Only SERVING counts
// as healthy; the other three are reported as not serving (ADR-006 D2 reads
// "SERVING 아님" as a health failure).
const (
	grpcStatusUnknown        = 0
	grpcStatusServing        = 1
	grpcStatusNotServing     = 2
	grpcStatusServiceUnknown = 3
)

// grpcCodeOK is the gRPC status code for a call that succeeded. Any other
// code means the call itself failed, which is not the same as the target
// reporting that it is not serving: an unimplemented Health service answers
// with a code, not with a status.
const grpcCodeOK = 0

var (
	errGRPCFrame      = errors.New("probe: malformed gRPC frame")
	errGRPCCompressed = errors.New("probe: gRPC response is compressed")
	errGRPCNoStatus   = errors.New("probe: response carries no grpc-status")
	errGRPCNoMessage  = errors.New("probe: gRPC call succeeded with no response message")
)

// grpcHealth performs one Health/Check on the connection already opened for
// the target and reports the response time and whether it answered SERVING
// (ADR-002 D1).
//
// The request asks for the overall server health: HealthCheckRequest.service
// is left empty, which is what the kubelet gRPC probe asks for too, so the
// Agent calls exactly the endpoint kubelet already calls.
func (p *Prober) grpcHealth(ctx context.Context, t wire.Target, conn net.Conn) health {
	u := "http://" + targetAddr(t) + grpcHealthPath
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(grpcEmptyMessage()))
	if err != nil {
		return health{outcome: wire.ProbeOutcomeError, err: err}
	}
	req.Header.Set("Content-Type", grpcContentType)
	// A gRPC response reports its status in trailers, so the client has to
	// announce that it accepts them. net/http accepts this one value.
	req.Header.Set("TE", "trailers")
	req.Header.Set("User-Agent", userAgent)
	if deadline, ok := ctx.Deadline(); ok {
		// The server's own limit for this call, in milliseconds, so it stops
		// working on a check the Agent has already given up on.
		ms := time.Until(deadline).Milliseconds()
		if ms < 1 {
			ms = 1
		}
		req.Header.Set("grpc-timeout", strconv.FormatInt(ms, 10)+"m")
	}
	return p.do(req, conn, true)
}

// grpcEmptyMessage is one length prefixed, uncompressed, empty message: the
// compression flag, then a four byte big-endian length of zero. An empty
// HealthCheckRequest encodes to no bytes at all, because proto3 writes
// nothing for a field left at its default.
func grpcEmptyMessage() []byte {
	return make([]byte, 5)
}

// grpcHealthResult reads a Health/Check response: the HTTP status, then the
// gRPC status from the trailers, then the serving status from the message.
//
// The three layers are separated on purpose. A non-200 is an HTTP failure and
// is reported as that status; a gRPC status other than OK means the call
// failed, for instance because the Health service is not registered, and is
// an error rather than a verdict about the target; only a successful call
// yields SERVING or not.
func grpcHealthResult(resp *http.Response, body []byte, elapsed float64) health {
	out := health{responseMS: elapsed}
	if resp.StatusCode != http.StatusOK {
		out.outcome = wire.ProbeOutcomeHTTPStatus
		out.httpStatus = resp.StatusCode
		out.err = fmt.Errorf("probe: gRPC health answered HTTP %d", resp.StatusCode)
		return out
	}
	// The HTTP status of a gRPC call is 200 whatever the call did, so it
	// carries no information beyond grpc-status and is not reported. Only the
	// non-200 above is, where it is the finding itself.

	code, haveCode := grpcCode(resp)
	if !haveCode {
		out.outcome = wire.ProbeOutcomeError
		out.err = errGRPCNoStatus
		return out
	}
	if code != grpcCodeOK {
		out.outcome = wire.ProbeOutcomeError
		out.err = fmt.Errorf("probe: gRPC health failed with status %d%s", code, grpcMessageSuffix(resp))
		return out
	}

	msg, err := grpcMessage(body)
	if err != nil {
		out.outcome = wire.ProbeOutcomeError
		out.err = err
		return out
	}
	serving, err := grpcServingStatus(msg)
	if err != nil {
		out.outcome = wire.ProbeOutcomeError
		out.err = err
		return out
	}
	if serving != grpcStatusServing {
		out.outcome = wire.ProbeOutcomeNotServing
		out.err = fmt.Errorf("probe: serving status %d", serving)
		return out
	}
	out.outcome = wire.ProbeOutcomeOK
	return out
}

// grpcCode reads grpc-status. A normal response puts it in the trailers; a
// response that carries no message at all ("Trailers-Only") puts it in the
// headers instead, so both are read.
func grpcCode(resp *http.Response) (int, bool) {
	raw := resp.Trailer.Get("Grpc-Status")
	if raw == "" {
		raw = resp.Header.Get("Grpc-Status")
	}
	if raw == "" {
		return 0, false
	}
	code, err := strconv.Atoi(raw)
	if err != nil {
		return 0, false
	}
	return code, true
}

// grpcMessageSuffix is grpc-message, if the server sent one, for the log
// line. The value is percent-encoded on the wire and is not decoded here: it
// only has to be readable in a log.
func grpcMessageSuffix(resp *http.Response) string {
	msg := resp.Trailer.Get("Grpc-Message")
	if msg == "" {
		msg = resp.Header.Get("Grpc-Message")
	}
	if msg == "" {
		return ""
	}
	return ": " + msg
}

// grpcMessage unwraps the first length prefixed message of a response body:
// one byte saying whether it is compressed, four bytes of big-endian length,
// then the message. A unary call answers with exactly one, so anything after
// it is ignored.
func grpcMessage(body []byte) ([]byte, error) {
	const prefix = 5
	if len(body) == 0 {
		return nil, errGRPCNoMessage
	}
	if len(body) < prefix {
		return nil, errGRPCFrame
	}
	if body[0] != 0 {
		// Nothing asked for a compressed response: the request sends no
		// grpc-accept-encoding, so a compressed one cannot be read and is
		// reported rather than guessed at.
		return nil, errGRPCCompressed
	}
	n := binary.BigEndian.Uint32(body[1:prefix])
	if uint64(n) > uint64(len(body)-prefix) {
		return nil, errGRPCFrame
	}
	return body[prefix : prefix+int(n)], nil
}

// grpcServingStatus reads HealthCheckResponse.status, field 1, a varint
// enum. Unknown fields are skipped rather than rejected, which is what
// protobuf requires of a reader and what lets a newer server add fields.
//
// A message with no field 1 is not an error: proto3 writes nothing for a
// field left at its default, so an absent status reads as UNKNOWN, which is
// not SERVING.
func grpcServingStatus(msg []byte) (int, error) {
	for len(msg) > 0 {
		tag, n := binary.Uvarint(msg)
		if n <= 0 {
			return 0, errGRPCFrame
		}
		msg = msg[n:]
		field := tag >> 3
		switch tag & 7 {
		case 0: // varint
			v, n := binary.Uvarint(msg)
			if n <= 0 {
				return 0, errGRPCFrame
			}
			msg = msg[n:]
			if field == 1 {
				return int(int32(v)), nil
			}
		case 1: // 64-bit
			if len(msg) < 8 {
				return 0, errGRPCFrame
			}
			msg = msg[8:]
		case 2: // length-delimited
			size, n := binary.Uvarint(msg)
			if n <= 0 {
				return 0, errGRPCFrame
			}
			msg = msg[n:]
			if size > uint64(len(msg)) {
				return 0, errGRPCFrame
			}
			msg = msg[size:]
		case 5: // 32-bit
			if len(msg) < 4 {
				return 0, errGRPCFrame
			}
			msg = msg[4:]
		default:
			// Group wire types are not used by this message and were removed
			// from proto3.
			return 0, errGRPCFrame
		}
	}
	return grpcStatusUnknown, nil
}
