package raft

import (
	"errors"
	"path/filepath"
	"syscall"
	"testing"
)

// Windows denies replacement while a handle omits FILE_SHARE_DELETE. This is
// a controlled reproduction of a replacement error, not evidence identifying
// which process caused the errors in the experiment matrix.
func TestWindowsDeniedStateReplacementDoesNotAcknowledgeVolatileTerm(t *testing.T) {
	n := faultTestNode(t, true)
	path, err := syscall.UTF16PtrFromString(filepath.Join(n.cfg.DataDir, "raft.state"))
	if err != nil {
		t.Fatal(err)
	}
	handle, err := syscall.CreateFile(path, syscall.GENERIC_READ, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	closed := false
	t.Cleanup(func() {
		if !closed {
			syscall.CloseHandle(handle)
		}
	})
	reply, err := n.appendEntriesHandler(AppendEntriesRequest{Term: 3, LeaderID: "n2"})
	if reply.Success || !errors.Is(err, ErrStorageFault) {
		t.Fatalf("locked replacement = %+v, %v", reply, err)
	}
	const errorSharingViolation syscall.Errno = 32
	if !errors.Is(err, syscall.ERROR_ACCESS_DENIED) && !errors.Is(err, errorSharingViolation) {
		t.Fatalf("expected Windows replacement denial, got %v", err)
	}
	if err := syscall.CloseHandle(handle); err != nil {
		t.Fatal(err)
	}
	closed = true
	// Previously this same-term heartbeat could succeed without saving term 3.
	reply, err = n.appendEntriesHandler(AppendEntriesRequest{Term: 3, LeaderID: "n2"})
	if reply.Success || !errors.Is(err, ErrStorageFault) {
		t.Fatalf("acknowledged volatile term: %+v, %v", reply, err)
	}
	assertFaultLatched(t, n)
	reopened, err := New(n.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.Status().Term != 2 {
		t.Fatalf("restart used unpublished state: %+v", reopened.Status())
	}
	reply, err = reopened.appendEntriesHandler(AppendEntriesRequest{Term: 3, LeaderID: "n2"})
	if err != nil || !reply.Success {
		t.Fatalf("replacement after reopening: %+v, %v", reply, err)
	}
}
