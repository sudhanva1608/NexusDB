// Package raft implements NexusDB's custom Raft election and log protocol.
package raft

import (
	"errors"
	"fmt"
	"math/rand"
	"net"
	"net/rpc"
	"sort"
	"sync"
	"time"

	"github.com/nexusdb/nexusdb/internal/metrics"
)

type Role string

const (
	Follower  Role = "follower"
	Candidate Role = "candidate"
	Leader    Role = "leader"
)

type Config struct {
	Performance        func(int) metrics.Report
	ID                 string
	ListenAddress      string
	DataDir            string
	Peers              map[string]string
	ElectionTimeoutMin time.Duration
	ElectionTimeoutMax time.Duration
	HeartbeatInterval  time.Duration
	RPCTimeout         time.Duration
	InboundRPCTimeout  time.Duration
	MaxRPCConnections  int
	Apply              func(Command) error
	Snapshot           func() ([]byte, error)
	Restore            func([]byte) error
	SnapshotEvery      uint64
}

type Status struct {
	ID           string `json:"id"`
	Role         Role   `json:"role"`
	Term         uint64 `json:"term"`
	VotedFor     string `json:"voted_for,omitempty"`
	LeaderID     string `json:"leader_id,omitempty"`
	PeerCount    int    `json:"peer_count"`
	CommitIndex  uint64 `json:"commit_index"`
	LastLogIndex uint64 `json:"last_log_index"`
	LastApplied  uint64 `json:"last_applied"`
	LastError    string `json:"last_error,omitempty"`
}

type RequestVoteRequest struct {
	Term         uint64
	CandidateID  string
	LastLogIndex uint64
	LastLogTerm  uint64
}
type RequestVoteResponse struct {
	Term        uint64
	VoteGranted bool
}
type AppendEntriesRequest struct {
	Snapshot     *Snapshot
	Term         uint64
	LeaderID     string
	PrevLogIndex uint64
	PrevLogTerm  uint64
	Entries      []LogEntry
	LeaderCommit uint64
}
type AppendEntriesResponse struct {
	Term          uint64
	Success       bool
	MatchIndex    uint64
	ConflictIndex uint64
}

type Node struct {
	requestSequence uint64
	requestEvents   []LogEvent
	trace           traceHistory
	snap            Snapshot
	diskFault       error
	peerFailures    map[string]RPCFailure
	cfg             Config
	mu              sync.Mutex
	state           persistentState
	log             []LogEntry
	role            Role
	leaderID        string
	votes           int
	lastError       string
	listener        net.Listener
	connectionMu    sync.Mutex
	connections     map[net.Conn]struct{}
	outbound        map[string]*peerRPC
	resetElection   chan struct{}
	stop            chan struct{}
	started         bool
	stopped         bool
	wg              sync.WaitGroup
	proposalMu      sync.Mutex
	replicateMu     map[string]*sync.Mutex
	nextIndex       map[string]uint64
	matchIndex      map[string]uint64
}

var (
	ErrAlreadyStarted = errors.New("raft: node is already started")
	ErrNotLeader      = errors.New("raft: node is not the leader")
	ErrNoQuorum       = errors.New("raft: command was not committed by a majority")
)

func New(cfg Config) (*Node, error) {
	if cfg.ID == "" {
		return nil, errors.New("raft: node ID must not be empty")
	}
	if cfg.ListenAddress == "" {
		return nil, errors.New("raft: listen address must not be empty")
	}
	if cfg.DataDir == "" {
		return nil, errors.New("raft: data directory must not be empty")
	}
	if cfg.ElectionTimeoutMin == 0 {
		cfg.ElectionTimeoutMin = 250 * time.Millisecond
	}
	if cfg.ElectionTimeoutMax == 0 {
		cfg.ElectionTimeoutMax = 450 * time.Millisecond
	}
	if cfg.HeartbeatInterval == 0 {
		cfg.HeartbeatInterval = 60 * time.Millisecond
	}
	if cfg.RPCTimeout == 0 {
		cfg.RPCTimeout = 100 * time.Millisecond
	}
	if cfg.ElectionTimeoutMin <= 0 || cfg.ElectionTimeoutMax <= cfg.ElectionTimeoutMin {
		return nil, errors.New("raft: election timeout range is invalid")
	}
	if cfg.HeartbeatInterval <= 0 || cfg.HeartbeatInterval >= cfg.ElectionTimeoutMin {
		return nil, errors.New("raft: heartbeat interval must be positive and less than the minimum election timeout")
	}
	if cfg.RPCTimeout <= 0 {
		return nil, errors.New("raft: RPC timeout must be positive")
	}
	if cfg.InboundRPCTimeout == 0 {
		cfg.InboundRPCTimeout = 5 * time.Second
	}
	if cfg.MaxRPCConnections == 0 {
		cfg.MaxRPCConnections = 128
	}
	if cfg.InboundRPCTimeout < 0 || cfg.MaxRPCConnections < 1 || cfg.MaxRPCConnections > 4096 {
		return nil, errors.New("raft: inbound timeout must be positive and connection limit must be 1–4096")
	}
	peers := make(map[string]string, len(cfg.Peers))
	for id, address := range cfg.Peers {
		if id == "" || address == "" {
			return nil, errors.New("raft: peer ID and address must not be empty")
		}
		if id == cfg.ID {
			return nil, errors.New("raft: peer list must not contain this node")
		}
		if _, _, err := net.SplitHostPort(address); err != nil {
			return nil, fmt.Errorf("raft: peer %q has invalid address: %w", id, err)
		}
		peers[id] = address
	}
	if cfg.SnapshotEvery > 0 && (cfg.Snapshot == nil || cfg.Restore == nil) {
		return nil, errors.New("raft: snapshot interval requires capture and restore callbacks")
	}
	cfg.Peers = peers
	state, err := loadState(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	if state.CurrentTerm == 0 && state.VotedFor != "" {
		return nil, errors.New("raft: invalid persistent vote for term zero")
	}
	if state.VotedFor != "" && state.VotedFor != cfg.ID {
		if _, known := peers[state.VotedFor]; !known {
			return nil, fmt.Errorf("raft: persisted vote references unknown member %q", state.VotedFor)
		}
	}
	log, err := loadLog(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	snap, log, err := recoverSnapshot(cfg, &state, log)
	if err != nil {
		return nil, err
	}
	if state.CommitIndex > snap.Index+uint64(len(log)) || state.LastApplied > state.CommitIndex {
		return nil, errors.New("raft: persistent commit state is ahead of the log")
	}
	if state.CommitIndex != 0 && cfg.Apply == nil {
		return nil, errors.New("raft: committed log recovery requires an apply function")
	}
	replicateMu := make(map[string]*sync.Mutex, len(peers))
	outbound := make(map[string]*peerRPC, len(peers))
	for id := range peers {
		replicateMu[id] = &sync.Mutex{}
		outbound[peers[id]] = newPeerRPC(peers[id])
	}
	return &Node{cfg: cfg, outbound: outbound, snap: snap, state: state, log: log, role: Follower, resetElection: make(chan struct{}, 1), stop: make(chan struct{}), connections: make(map[net.Conn]struct{}), replicateMu: replicateMu, nextIndex: make(map[string]uint64), matchIndex: make(map[string]uint64)}, nil
}

func (n *Node) Start() error {
	n.mu.Lock()
	if err := n.applyCommittedLocked(); err != nil {
		n.mu.Unlock()
		return err
	}
	n.mu.Unlock()
	n.mu.Lock()
	if n.started {
		n.mu.Unlock()
		return ErrAlreadyStarted
	}
	if n.stopped {
		n.mu.Unlock()
		return errors.New("raft: stopped node cannot be restarted")
	}
	n.mu.Unlock()
	listener, err := net.Listen("tcp", n.cfg.ListenAddress)
	if err != nil {
		return fmt.Errorf("raft: listen %s: %w", n.cfg.ListenAddress, err)
	}
	n.mu.Lock()
	n.listener = listener
	n.started = true
	n.mu.Unlock()
	rpcServer := rpc.NewServer()
	if err := rpcServer.RegisterName("Raft", &rpcService{node: n}); err != nil {
		_ = listener.Close()
		return fmt.Errorf("raft: register RPC service: %w", err)
	}
	n.wg.Add(3)
	go n.acceptLoop(rpcServer)
	go n.electionLoop()
	go n.heartbeatLoop()
	n.signalElectionReset()
	return nil
}

func (n *Node) Stop() error {
	n.mu.Lock()
	if n.stopped {
		n.mu.Unlock()
		return nil
	}
	n.stopped = true
	started := n.started
	listener := n.listener
	n.mu.Unlock()
	close(n.stop)
	for _, peer := range n.outbound {
		peer.close()
	}
	if listener != nil {
		_ = listener.Close()
	}
	n.connectionMu.Lock()
	for connection := range n.connections {
		connection.Close()
	}
	n.connectionMu.Unlock()
	if started {
		n.wg.Wait()
	}
	return nil
}

func (n *Node) Status() Status {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.statusLocked()
}

func (n *Node) statusLocked() Status {
	return Status{ID: n.cfg.ID, Role: n.role, Term: n.state.CurrentTerm, VotedFor: n.state.VotedFor, LeaderID: n.leaderID, PeerCount: len(n.cfg.Peers), CommitIndex: n.state.CommitIndex, LastLogIndex: n.lastIndexLocked(), LastApplied: n.state.LastApplied, LastError: n.lastError}
}

func (n *Node) Address() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.listener == nil {
		return n.cfg.ListenAddress
	}
	return n.listener.Addr().String()
}

// Propose appends a state-machine command and returns only after a majority has
// durably stored it and the local state machine has applied it. A timeout or
// lost majority can leave the command's outcome uncertain; a later leader may
// commit the entry.
func (n *Node) Propose(command Command) error {
	return n.ProposeInTerm(0, command)
}

// LeaderTerm returns zero when this process cannot serve leader operations.
func (n *Node) LeaderTerm() uint64 {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.stopped || n.diskFault != nil || n.role != Leader {
		return 0
	}
	return n.state.CurrentTerm
}

// ProposeInTerm rejects a mutation validated in an earlier leadership term.
// A zero expected term is used for proposals independent of a prior read.
func (n *Node) ProposeInTerm(expected uint64, command Command) error {
	if !validCommand(command) {
		return errors.New("raft: invalid state-machine command")
	}
	if n.cfg.Apply == nil {
		return errors.New("raft: state-machine apply function is not configured")
	}
	n.proposalMu.Lock()
	defer n.proposalMu.Unlock()

	n.mu.Lock()
	if n.diskFault != nil {
		err := n.diskFault
		n.mu.Unlock()
		return err
	}
	if n.role != Leader || (expected != 0 && expected != n.state.CurrentTerm) {
		n.mu.Unlock()
		return ErrNotLeader
	}
	if n.stopped {
		n.mu.Unlock()
		return errors.New("raft: node is stopped")
	}
	entry := LogEntry{Index: n.lastIndexLocked() + 1, Term: n.state.CurrentTerm, Command: cloneCommand(command)}
	n.log = append(n.log, entry)
	if err := n.saveLogLocked(n.log); err != nil {
		n.log = n.log[:len(n.log)-1]
		n.lastError = err.Error()
		n.mu.Unlock()
		return err
	}
	n.matchIndex[n.cfg.ID] = entry.Index
	n.traceLocked("log.appended", "", entry.Index, 1)
	term := n.state.CurrentTerm
	peerIDs := n.sortedPeerIDsLocked()
	if err := n.advanceCommitLocked(); err != nil {
		n.lastError = err.Error()
		n.mu.Unlock()
		return err
	}
	n.mu.Unlock()

	var wg sync.WaitGroup
	for _, peerID := range peerIDs {
		wg.Add(1)
		go func(id string) { defer wg.Done(); n.replicateToPeer(id, term) }(peerID)
	}
	wg.Wait()

	n.mu.Lock()
	defer n.mu.Unlock()
	if n.diskFault != nil {
		return n.diskFault
	}
	if n.stopped || n.role != Leader || n.state.CurrentTerm != term {
		return ErrNotLeader
	}
	if n.state.CommitIndex < entry.Index {
		return ErrNoQuorum
	}
	if n.state.LastApplied < entry.Index {
		if n.lastError != "" {
			return errors.New(n.lastError)
		}
		return errors.New("raft: committed command has not been applied")
	}
	return nil
}

// ReadBarrier confirms leadership with a current-term committed log entry. A
// successful proposal has been stored on a majority, and its local apply is
// complete before this method returns; callers can then safely read local
// state at least through that point.
func (n *Node) ReadBarrier() error {
	return n.Propose(Command{Operation: "noop"})
}

func (n *Node) lastLogLocked() (uint64, uint64) {
	if len(n.log) == 0 {
		return n.snap.Index, n.snap.Term
	}
	entry := n.log[len(n.log)-1]
	return entry.Index, entry.Term
}

func (n *Node) advanceCommitLocked() error {
	lastIndex := n.lastIndexLocked()
	for index := lastIndex; index > n.state.CommitIndex; index-- {
		if n.log[index-n.snap.Index-1].Term != n.state.CurrentTerm {
			continue
		}
		replicated := 1
		for peerID := range n.cfg.Peers {
			if n.matchIndex[peerID] >= index {
				replicated++
			}
		}
		if n.hasMajority(replicated) {
			previousCommit := n.state.CommitIndex
			n.state.CommitIndex = index
			if err := n.saveStateLocked(); err != nil {
				n.state.CommitIndex = previousCommit
				return err
			}
			n.traceLocked("commit.advanced", "", index, 0)
			return n.applyCommittedLocked()
		}
	}
	return nil
}

func (n *Node) applyCommittedLocked() error {
	if n.diskFault != nil {
		return n.diskFault
	}
	for n.state.LastApplied < n.state.CommitIndex {
		index := n.state.LastApplied + 1
		if index == 0 || index > n.lastIndexLocked() {
			return fmt.Errorf("raft: committed index %d is outside the log", index)
		}
		if n.cfg.Apply == nil {
			return errors.New("raft: committed log recovery requires an apply function")
		}
		command := cloneCommand(n.log[index-n.snap.Index-1].Command)
		var err error
		if command.Operation != "noop" {
			err = n.cfg.Apply(command)
		}
		if err != nil {
			return n.failStorageLocked(fmt.Errorf("raft: apply committed index %d: %w", index, err))
		}
		n.state.LastApplied = index
		if err := n.saveStateLocked(); err != nil {
			return err
		}
	}
	n.lastError = ""
	return n.maybeCompactLocked()
}

func cloneCommand(command Command) Command {
	command.Value = append([]byte(nil), command.Value...)
	return command
}

func cloneEntries(entries []LogEntry) []LogEntry {
	copyOfEntries := make([]LogEntry, len(entries))
	for i, entry := range entries {
		copyOfEntries[i] = entry
		copyOfEntries[i].Command = cloneCommand(entry.Command)
	}
	return copyOfEntries
}

func minUint64(a, b uint64) uint64 {
	if a < b {
		return a
	}
	return b
}

func (n *Node) acceptLoop(server *rpc.Server) {
	defer n.wg.Done()
	for {
		conn, err := n.listener.Accept()
		if err != nil {
			select {
			case <-n.stop:
				return
			default:
			}
			continue
		}
		n.connectionMu.Lock()
		select {
		case <-n.stop:
			n.connectionMu.Unlock()
			conn.Close()
			return
		default:
		}
		if len(n.connections) >= n.cfg.MaxRPCConnections {
			n.connectionMu.Unlock()
			conn.Close()
			continue
		}
		n.connections[conn] = struct{}{}
		n.wg.Add(1)
		n.connectionMu.Unlock()
		go func() {
			defer n.wg.Done()
			defer func() {
				conn.Close()
				n.connectionMu.Lock()
				delete(n.connections, conn)
				n.connectionMu.Unlock()
			}()
			server.ServeCodec(newDeadlineCodec(conn, n.cfg.InboundRPCTimeout))
		}()
	}
}

func (n *Node) electionLoop() {
	defer n.wg.Done()
	for {
		n.mu.Lock()
		isLeader := n.role == Leader
		n.mu.Unlock()
		if isLeader {
			select {
			case <-n.stop:
				return
			case <-n.resetElection:
				continue
			}
		}
		timer := time.NewTimer(n.randomElectionTimeout())
		select {
		case <-n.stop:
			timer.Stop()
			return
		case <-n.resetElection:
			timer.Stop()
		case <-timer.C:
			n.startElection()
		}
	}
}

func (n *Node) heartbeatLoop() {
	defer n.wg.Done()
	ticker := time.NewTicker(n.cfg.HeartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-n.stop:
			return
		case <-ticker.C:
			n.mu.Lock()
			leader, term := n.role == Leader, n.state.CurrentTerm
			n.mu.Unlock()
			if leader {
				n.broadcastHeartbeat(term)
			}
		}
	}
}

func (n *Node) startElection() {
	n.mu.Lock()
	if n.diskFault != nil || n.stopped || n.role == Leader {
		n.mu.Unlock()
		return
	}
	// A heartbeat or granted vote can reset the election while its timer is
	// ready or while the election loop is waiting for the node lock.
	select {
	case <-n.resetElection:
		n.mu.Unlock()
		return
	default:
	}
	if n.state.CurrentTerm == ^uint64(0) {
		n.lastError = "raft: term counter overflow"
		n.role = Follower
		n.mu.Unlock()
		n.signalElectionReset()
		return
	}
	n.state.CurrentTerm++
	term := n.state.CurrentTerm
	n.state.VotedFor = n.cfg.ID
	n.role = Candidate
	n.leaderID = ""
	n.votes = 1
	lastIndex, lastTerm := n.lastLogLocked()
	if err := n.saveStateLocked(); err != nil {
		n.role = Follower
		n.lastError = err.Error()
		n.mu.Unlock()
		n.signalElectionReset()
		return
	}
	n.lastError = ""
	peerIDs := n.sortedPeerIDsLocked()
	n.traceLocked("election.started", "", lastIndex, 0)
	won := n.hasMajority(n.votes)
	n.mu.Unlock()
	if won {
		n.becomeLeader(term)
		return
	}
	for _, peerID := range peerIDs {
		go n.requestVote(peerID, term, lastIndex, lastTerm)
	}
}

func (n *Node) requestVote(peerID string, term, lastLogIndex, lastLogTerm uint64) {
	n.mu.Lock()
	address := n.cfg.Peers[peerID]
	n.traceLocked("vote.request.sent", peerID, lastLogIndex, 0)
	n.mu.Unlock()
	var response RequestVoteResponse
	err := n.outbound[address].call("Raft.RequestVote", RequestVoteRequest{Term: term, CandidateID: n.cfg.ID, LastLogIndex: lastLogIndex, LastLogTerm: lastLogTerm}, &response, n.cfg.RPCTimeout)
	if err != nil {
		n.recordRPCFailure(peerID, "RequestVote", err)
		return
	}
	n.mu.Lock()
	if n.stopped || n.diskFault != nil {
		n.mu.Unlock()
		return
	}
	if response.Term > n.state.CurrentTerm {
		n.becomeFollowerLocked(response.Term, "")
		if err := n.saveStateLocked(); err != nil {
			n.lastError = err.Error()
		}
		n.mu.Unlock()
		n.signalElectionReset()
		return
	}
	if response.VoteGranted && n.role == Candidate && n.state.CurrentTerm == term {
		n.votes++
		n.traceLocked("vote.received", peerID, lastLogIndex, n.votes)
		won := n.hasMajority(n.votes)
		n.mu.Unlock()
		if won {
			n.becomeLeader(term)
		}
		return
	}
	n.mu.Unlock()
}

func (n *Node) becomeLeader(term uint64) {
	n.mu.Lock()
	if n.stopped || n.diskFault != nil || n.role != Candidate || n.state.CurrentTerm != term {
		n.mu.Unlock()
		return
	}
	n.role = Leader
	n.traceLocked("election.won", "", n.lastIndexLocked(), n.votes)
	n.leaderID = n.cfg.ID
	n.lastError = ""
	lastIndex := n.lastIndexLocked()
	for peerID := range n.cfg.Peers {
		n.nextIndex[peerID] = lastIndex + 1
		n.matchIndex[peerID] = 0
	}
	n.mu.Unlock()
	n.signalElectionReset()
	n.broadcastHeartbeat(term)
}

func (n *Node) broadcastHeartbeat(term uint64) {
	n.mu.Lock()
	if n.stopped || n.diskFault != nil || n.role != Leader || n.state.CurrentTerm != term {
		n.mu.Unlock()
		return
	}
	peerIDs := n.sortedPeerIDsLocked()
	n.mu.Unlock()
	for _, peerID := range peerIDs {
		// A slow RPC already carries a heartbeat. Avoid queuing a goroutine
		// behind it on each timer tick while the peer is unavailable.
		lock := n.replicateMu[peerID]
		if lock.TryLock() {
			go func(id string) { defer lock.Unlock(); n.replicateLockedPeer(id, term) }(peerID)
		}
	}
}

func (n *Node) replicateToPeer(peerID string, term uint64) bool {
	peerLock := n.replicateMu[peerID]
	peerLock.Lock()
	defer peerLock.Unlock()
	return n.replicateLockedPeer(peerID, term)
}

func (n *Node) replicateLockedPeer(peerID string, term uint64) bool {
	n.mu.Lock()
	target := n.lastIndexLocked()
	maxAttempts := len(n.log) + 3
	n.mu.Unlock()
	retriedTimeout := false
	for attempts := 0; attempts < maxAttempts; attempts++ {
		n.mu.Lock()
		if n.stopped || n.diskFault != nil || n.role != Leader || n.state.CurrentTerm != term {
			n.mu.Unlock()
			return false
		}
		next := n.nextIndex[peerID]
		if next == 0 {
			next = 1
			n.nextIndex[peerID] = next
		}
		if next > n.lastIndexLocked()+1 {
			next = n.lastIndexLocked() + 1
			n.nextIndex[peerID] = next
		}
		prevIndex := next - 1
		request := AppendEntriesRequest{Term: term, LeaderID: n.cfg.ID, LeaderCommit: n.state.CommitIndex}
		if next <= n.snap.Index {
			snapshot := n.snap
			request.Snapshot = &snapshot
		} else {
			request.PrevLogIndex = prevIndex
			request.PrevLogTerm = n.termAtLocked(prevIndex)
			request.Entries = cloneEntries(n.log[next-n.snap.Index-1:])
		}
		address := n.cfg.Peers[peerID]
		n.mu.Unlock()

		var response AppendEntriesResponse
		if err := n.outbound[address].call("Raft.AppendEntries", request, &response, n.cfg.RPCTimeout); err != nil {
			n.recordRPCFailure(peerID, "AppendEntries", err)
			var timeout net.Error
			if !retriedTimeout && errors.As(err, &timeout) && timeout.Timeout() {
				retriedTimeout = true
				continue
			}
			return false
		}
		n.mu.Lock()
		if n.stopped || n.diskFault != nil {
			n.mu.Unlock()
			return false
		}
		if response.Term > n.state.CurrentTerm {
			n.becomeFollowerLocked(response.Term, "")
			if err := n.saveStateLocked(); err != nil {
				n.lastError = err.Error()
			}
			n.mu.Unlock()
			n.signalElectionReset()
			return false
		}
		if n.stopped || n.diskFault != nil || n.role != Leader || n.state.CurrentTerm != term {
			n.mu.Unlock()
			return false
		}
		if response.Success {
			matched := prevIndex + uint64(len(request.Entries))
			if request.Snapshot != nil {
				matched = request.Snapshot.Index
				n.traceLocked("snapshot.ack", peerID, matched, 0)
			} else if len(request.Entries) > 0 {
				n.traceLocked("append.ack", peerID, matched, len(request.Entries))
			} else {
				n.traceLocked("heartbeat", peerID, matched, 0)
			}
			if response.MatchIndex < matched {
				matched = response.MatchIndex
			}
			if matched > n.matchIndex[peerID] {
				n.matchIndex[peerID] = matched
			}
			n.nextIndex[peerID] = n.matchIndex[peerID] + 1
			if err := n.advanceCommitLocked(); err != nil {
				n.lastError = err.Error()
			}
			n.mu.Unlock()
			// Installing a snapshot can leave a retained suffix to deliver.
			// The proposal round should try that suffix before reporting back.
			if matched < target && matched >= next && request.Snapshot != nil {
				continue
			}
			return true
		}
		conflict := response.ConflictIndex
		if conflict == 0 {
			conflict = 1
		}
		if conflict >= next {
			conflict = next - 1
		}
		if conflict == 0 {
			conflict = 1
		}
		if response.ConflictIndex > next && response.ConflictIndex <= n.lastIndexLocked()+1 {
			conflict = response.ConflictIndex
		}
		n.nextIndex[peerID] = conflict
		n.traceLocked("log.retry", peerID, conflict, 0)
		n.mu.Unlock()
	}
	return false
}

func (n *Node) requestVoteHandler(request RequestVoteRequest) (RequestVoteResponse, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	response := RequestVoteResponse{Term: n.state.CurrentTerm}
	if n.diskFault != nil {
		return response, n.diskFault
	}
	if n.stopped || request.CandidateID == "" || request.CandidateID == n.cfg.ID {
		return response, nil
	}
	if _, known := n.cfg.Peers[request.CandidateID]; !known {
		return response, nil
	}
	n.traceLocked("vote.request.received", request.CandidateID, request.LastLogIndex, 0)
	if request.Term < n.state.CurrentTerm {
		return response, nil
	}
	if request.Term > n.state.CurrentTerm {
		n.becomeFollowerLocked(request.Term, "")
		if err := n.saveStateLocked(); err != nil {
			n.lastError = err.Error()
			return RequestVoteResponse{Term: n.state.CurrentTerm}, err
		}
	}
	lastIndex, lastTerm := n.lastLogLocked()
	upToDate := request.LastLogTerm > lastTerm || (request.LastLogTerm == lastTerm && request.LastLogIndex >= lastIndex)
	if !upToDate {
		return RequestVoteResponse{Term: n.state.CurrentTerm}, nil
	}
	if n.state.VotedFor == "" || n.state.VotedFor == request.CandidateID {
		n.state.VotedFor = request.CandidateID
		if err := n.saveStateLocked(); err != nil {
			n.lastError = err.Error()
			return RequestVoteResponse{Term: n.state.CurrentTerm}, err
		}
		response.Term = n.state.CurrentTerm
		response.VoteGranted = true
		n.traceLocked("vote.granted", request.CandidateID, lastIndex, 0)
		n.lastError = ""
		n.signalElectionReset()
	}
	return response, nil
}

func (n *Node) appendEntriesHandler(request AppendEntriesRequest) (AppendEntriesResponse, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	response := AppendEntriesResponse{Term: n.state.CurrentTerm}
	if n.diskFault != nil {
		return response, n.diskFault
	}
	if n.stopped || request.LeaderID == "" || request.LeaderID == n.cfg.ID {
		return response, nil
	}
	if _, known := n.cfg.Peers[request.LeaderID]; !known {
		return response, nil
	}
	if request.Term < n.state.CurrentTerm {
		return response, nil
	}
	if request.Term > n.state.CurrentTerm {
		n.becomeFollowerLocked(request.Term, request.LeaderID)
		if err := n.saveStateLocked(); err != nil {
			n.lastError = err.Error()
			return AppendEntriesResponse{Term: n.state.CurrentTerm}, err
		}
	} else {
		transition := n.role != Follower || n.leaderID != request.LeaderID
		n.role = Follower
		n.leaderID = request.LeaderID
		if transition {
			n.traceLocked("state.follower", request.LeaderID, n.lastIndexLocked(), 0)
		}
	}
	response.Term = n.state.CurrentTerm
	lastIndex := n.lastIndexLocked()
	if request.Snapshot != nil {
		return n.installSnapshotLocked(request)
	}
	if request.PrevLogIndex < n.snap.Index {
		return AppendEntriesResponse{Term: n.state.CurrentTerm, ConflictIndex: n.snap.Index + 1}, nil
	}
	if request.PrevLogIndex > lastIndex {
		response.ConflictIndex = lastIndex + 1
		n.signalElectionReset()
		return response, nil
	}
	if request.PrevLogIndex > 0 && n.termAtLocked(request.PrevLogIndex) != request.PrevLogTerm {
		conflictTerm := n.termAtLocked(request.PrevLogIndex)
		first := request.PrevLogIndex
		for first > n.snap.Index+1 && n.termAtLocked(first-1) == conflictTerm {
			first--
		}
		response.ConflictIndex = first
		n.signalElectionReset()
		return response, nil
	}
	updatedLog := n.log
	if len(request.Entries) > 0 {
		updatedLog = cloneEntries(n.log)
	}
	changed := false
	var replaced uint64
	previousTerm := request.PrevLogTerm
	for i, incoming := range request.Entries {
		wantIndex := request.PrevLogIndex + uint64(i) + 1
		if incoming.Index != wantIndex || incoming.Term == 0 || incoming.Term < previousTerm || incoming.Term > request.Term || !validCommand(incoming.Command) {
			return AppendEntriesResponse{Term: n.state.CurrentTerm}, errors.New("raft: invalid AppendEntries log entry")
		}
		previousTerm = incoming.Term
		if incoming.Index <= n.snap.Index+uint64(len(updatedLog)) {
			local := updatedLog[incoming.Index-n.snap.Index-1]
			if local.Term == incoming.Term && commandsEqual(local.Command, incoming.Command) {
				continue
			}
			if incoming.Index <= n.state.CommitIndex {
				return AppendEntriesResponse{Term: n.state.CurrentTerm}, errors.New("raft: attempted to replace a committed log entry")
			}
			updatedLog = updatedLog[:incoming.Index-n.snap.Index-1]
			replaced = incoming.Index
			changed = true
		}
		updatedLog = append(updatedLog, cloneEntries([]LogEntry{incoming})[0])
		changed = true
	}
	if changed {
		if err := n.saveLogLocked(updatedLog); err != nil {
			n.lastError = err.Error()
			return AppendEntriesResponse{Term: n.state.CurrentTerm}, err
		}
		n.log = updatedLog
		if replaced != 0 {
			n.traceLocked("log.reconciled", request.LeaderID, replaced, 0)
		}
	}
	lastIndex = request.PrevLogIndex + uint64(len(request.Entries))
	if request.LeaderCommit > n.state.CommitIndex {
		newCommit := minUint64(request.LeaderCommit, lastIndex)
		if newCommit > n.state.CommitIndex {
			previousCommit := n.state.CommitIndex
			n.state.CommitIndex = newCommit
			if err := n.saveStateLocked(); err != nil {
				n.state.CommitIndex = previousCommit
				n.lastError = err.Error()
				return AppendEntriesResponse{Term: n.state.CurrentTerm}, err
			}
			if err := n.applyCommittedLocked(); err != nil {
				n.lastError = err.Error()
				return AppendEntriesResponse{Term: n.state.CurrentTerm}, err
			}
			n.traceLocked("commit.advanced", request.LeaderID, newCommit, 0)
		}
	}
	n.signalElectionReset()
	if len(request.Entries) > 0 {
		n.traceLocked("append.received", request.LeaderID, lastIndex, len(request.Entries))
	} else {
		n.traceLocked("heartbeat", request.LeaderID, lastIndex, 0)
	}
	return AppendEntriesResponse{Term: n.state.CurrentTerm, Success: true, MatchIndex: lastIndex}, nil
}

func commandsEqual(a, b Command) bool {
	if a.Operation != b.Operation || a.Key != b.Key || len(a.Value) != len(b.Value) {
		return false
	}
	for i := range a.Value {
		if a.Value[i] != b.Value[i] {
			return false
		}
	}
	return true
}

func (n *Node) becomeFollowerLocked(term uint64, leaderID string) {
	n.state.CurrentTerm = term
	n.state.VotedFor = ""
	n.role = Follower
	n.leaderID = leaderID
	n.votes = 0
	n.traceLocked("state.follower", leaderID, n.lastIndexLocked(), 0)
	n.signalElectionReset()
}

func (n *Node) signalElectionReset() {
	select {
	case n.resetElection <- struct{}{}:
	default:
	}
}
func (n *Node) hasMajority(votes int) bool { return votes > (len(n.cfg.Peers)+1)/2 }
func (n *Node) sortedPeerIDsLocked() []string {
	ids := make([]string, 0, len(n.cfg.Peers))
	for id := range n.cfg.Peers {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}
func (n *Node) randomElectionTimeout() time.Duration {
	span := n.cfg.ElectionTimeoutMax - n.cfg.ElectionTimeoutMin
	return n.cfg.ElectionTimeoutMin + time.Duration(rand.Int63n(int64(span)))
}

func rpcCall(address, method string, args, reply any, timeout time.Duration) error {
	conn, err := net.DialTimeout("tcp", address, timeout)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	client := rpc.NewClient(conn)
	defer client.Close()
	return client.Call(method, args, reply)
}

type rpcService struct{ node *Node }

func (r *rpcService) RequestVote(request RequestVoteRequest, reply *RequestVoteResponse) error {
	response, err := r.node.requestVoteHandler(request)
	*reply = response
	return err
}
func (r *rpcService) AppendEntries(request AppendEntriesRequest, reply *AppendEntriesResponse) error {
	response, err := r.node.appendEntriesHandler(request)
	*reply = response
	return err
}
