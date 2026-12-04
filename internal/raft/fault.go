package raft

import (
	"errors"
	"fmt"
)

// ErrStorageFault means this instance must be reopened from durable state before
// participating again. A failed mutation can still have an uncertain outcome.
var ErrStorageFault = errors.New("raft: storage failure; restart required")

// failStorageLocked preserves the first fault. Rolling back an in-memory field
// is insufficient after a failed sync, replacement, or state-machine apply:
// disk may already contain some of the operation's effects.
func (n *Node) failStorageLocked(err error) error {
	if n.diskFault == nil {
		n.diskFault = fmt.Errorf("%w: %w", ErrStorageFault, err)
		n.lastError = n.diskFault.Error()
		n.role = Follower
		n.leaderID = ""
		n.votes = 0
		n.traceLocked("storage.failed", "", n.state.LastApplied, 0)
		n.signalElectionReset()
	}
	return n.diskFault
}

func (n *Node) saveStateLocked() error {
	if n.diskFault != nil {
		return n.diskFault
	}
	if err := saveState(n.cfg.DataDir, n.state); err != nil {
		return n.failStorageLocked(err)
	}
	return nil
}

func (n *Node) saveLogLocked(entries []LogEntry) error {
	if n.diskFault != nil {
		return n.diskFault
	}
	if err := saveLog(n.cfg.DataDir, entries); err != nil {
		return n.failStorageLocked(err)
	}
	return nil
}
