package checkpointer_conformance_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"

	"crew-go/compose_v2"
	"crew-go/compose_v2/checkpointer_conformance"
)

type faultyCheckpoint struct {
	compose_v2.Checkpointer
	fault string
}

func (s faultyCheckpoint) SaveNS(ctx context.Context, sid, ns string, cp *compose_v2.Checkpoint) error {
	if s.fault == "save" {
		return errors.New("fixture write failed")
	}
	return s.Checkpointer.SaveNS(ctx, sid, ns, cp)
}

func (s faultyCheckpoint) LoadNS(ctx context.Context, sid, ns string) (*compose_v2.Checkpoint, error) {
	switch s.fault {
	case "load":
		return nil, errors.New("fixture read failed")
	case "missing":
		return nil, nil
	default:
		return s.Checkpointer.LoadNS(ctx, sid, ns)
	}
}

func (s faultyCheckpoint) ExistsNS(ctx context.Context, sid, ns string) (bool, error) {
	exists, err := s.Checkpointer.ExistsNS(ctx, sid, ns)
	if s.fault == "deleted" && err == nil && !exists {
		return false, errors.New("fixture existence query failed")
	}
	return exists, err
}

func TestConformanceRejectsBackendFailure(t *testing.T) {
	// 套件须让 testing.T 失败，使用子进程观察其真实退出状态与报告。
	const faultKey = "CREW_TEST_CHECKPOINTER_CONFORMANCE_FAULT"
	if fault := os.Getenv(faultKey); fault != "" {
		checkpointer_conformance.RunCheckpointerTests(t, func() compose_v2.Checkpointer {
			return faultyCheckpoint{compose_v2.NewInMemoryCheckpointer(), fault}
		})
		return
	}
	const roundtrip = "SaveLoad/SaveNS_Auto_Fills_ID_And_NS"
	for _, tc := range []struct{ fault, path, want string }{
		{"save", roundtrip, "fixture write failed"},
		{"load", roundtrip, "fixture read failed"},
		{"missing", roundtrip, "expected saved checkpoint"},
		{"deleted", "Delete/DeleteSubtree_Exact_NS_Returns_1", "fixture existence query failed"},
	} {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestConformanceRejectsBackendFailure$/"+tc.path+"$")
		cmd.Env = append(os.Environ(), faultKey+"="+tc.fault)
		out, err := cmd.CombinedOutput()
		if err == nil || !bytes.Contains(out, []byte(tc.want)) || bytes.Contains(out, []byte("panic:")) {
			t.Fatalf("%s: 预期套件报告 %q，实际 err=%v\n%s", tc.fault, tc.want, err, out)
		}
	}
}
