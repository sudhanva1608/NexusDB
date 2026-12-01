// Package raft implements NexusDB's Raft election and heartbeat protocol.
// Log replication and commitment are added in the next milestone.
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
)

type Role string

const (
	Follower  Role = "follower"
	Candidate Role = "candidate"
	Leader    Role = "leader"
)

type Config struct {
	ID                 string
	ListenAddress      string
	DataDir            string
	Peers              map[string]string
	ElectionTimeoutMin time.Duration
	ElectionTimeoutMax time.Duration
	HeartbeatInterval  time.Duration
	RPCTimeout         time.Duration
}

type Status struct {
	ID        string `json:"id"`
	Role      Role   `json:"role"`
	Term      uint64 `json:"term"`
	VotedFor  string `json:"voted_for,omitempty"`
	LeaderID  string `json:"leader_id,omitempty"`
	PeerCount int    `json:"peer_count"`
	LastError string `json:"last_error,omitempty"`
}

type RequestVoteRequest struct {
	Term        uint64
	CandidateID string
}
type RequestVoteResponse struct {
	Term        uint64
	VoteGranted bool
}
type AppendEntriesRequest struct {
	Term     uint64
	LeaderID string
}
type AppendEntriesResponse struct {
	Term    uint64
	Success bool
}

type Node struct {
	cfg           Config
	mu            sync.Mutex
	state         persistentState
	role          Role
	leaderID      string
	votes         int
	lastError     string
	listener      net.Listener
	resetElection chan struct{}
	stop          chan struct{}
	started       bool
	stopped       bool
	wg            sync.WaitGroup
}

var ErrAlreadyStarted = errors.New("raft: node is already started")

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
	return &Node{cfg: cfg, state: state, role: Follower, resetElection: make(chan struct{}, 1), stop: make(chan struct{})}, nil
}

func (n *Node) Start() error {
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
	if listener != nil {
		_ = listener.Close()
	}
	if started {
		n.wg.Wait()
	}
	return nil
}

func (n *Node) Status() Status {
	n.mu.Lock()
	defer n.mu.Unlock()
	return Status{ID: n.cfg.ID, Role: n.role, Term: n.state.CurrentTerm, VotedFor: n.state.VotedFor, LeaderID: n.leaderID, PeerCount: len(n.cfg.Peers), LastError: n.lastError}
}

func (n *Node) Address() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.listener == nil {
		return n.cfg.ListenAddress
	}
	return n.listener.Addr().String()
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
		n.wg.Add(1)
		go func() { defer n.wg.Done(); server.ServeConn(conn) }()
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
			if !timer.Stop() {
				<-timer.C
			}
			return
		case <-n.resetElection:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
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
	if n.stopped || n.role == Leader {
		n.mu.Unlock()
		return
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
	if err := saveState(n.cfg.DataDir, n.state); err != nil {
		n.role = Follower
		n.lastError = err.Error()
		n.mu.Unlock()
		n.signalElectionReset()
		return
	}
	n.lastError = ""
	peerIDs := n.sortedPeerIDsLocked()
	won := n.hasMajority(n.votes)
	n.mu.Unlock()
	if won {
		n.becomeLeader(term)
		return
	}
	for _, peerID := range peerIDs {
		go n.requestVote(peerID, term)
	}
}

func (n *Node) requestVote(peerID string, term uint64) {
	n.mu.Lock()
	address := n.cfg.Peers[peerID]
	n.mu.Unlock()
	var response RequestVoteResponse
	err := rpcCall(address, "Raft.RequestVote", RequestVoteRequest{Term: term, CandidateID: n.cfg.ID}, &response, n.cfg.RPCTimeout)
	if err != nil {
		return
	}
	n.mu.Lock()
	if response.Term > n.state.CurrentTerm {
		n.becomeFollowerLocked(response.Term, "")
		if err := saveState(n.cfg.DataDir, n.state); err != nil {
			n.lastError = err.Error()
		}
		n.mu.Unlock()
		n.signalElectionReset()
		return
	}
	if response.VoteGranted && n.role == Candidate && n.state.CurrentTerm == term {
		n.votes++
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
	if n.role != Candidate || n.state.CurrentTerm != term {
		n.mu.Unlock()
		return
	}
	n.role = Leader
	n.leaderID = n.cfg.ID
	n.lastError = ""
	n.mu.Unlock()
	n.signalElectionReset()
	n.broadcastHeartbeat(term)
}

func (n *Node) broadcastHeartbeat(term uint64) {
	n.mu.Lock()
	if n.role != Leader || n.state.CurrentTerm != term {
		n.mu.Unlock()
		return
	}
	peerIDs := n.sortedPeerIDsLocked()
	n.mu.Unlock()
	for _, peerID := range peerIDs {
		go n.sendHeartbeat(peerID, term)
	}
}

func (n *Node) sendHeartbeat(peerID string, term uint64) {
	n.mu.Lock()
	address := n.cfg.Peers[peerID]
	n.mu.Unlock()
	var response AppendEntriesResponse
	err := rpcCall(address, "Raft.AppendEntries", AppendEntriesRequest{Term: term, LeaderID: n.cfg.ID}, &response, n.cfg.RPCTimeout)
	if err != nil {
		return
	}
	if response.Term <= term {
		return
	}
	n.mu.Lock()
	if response.Term > n.state.CurrentTerm {
		n.becomeFollowerLocked(response.Term, "")
		if err := saveState(n.cfg.DataDir, n.state); err != nil {
			n.lastError = err.Error()
		}
		n.mu.Unlock()
		n.signalElectionReset()
		return
	}
	n.mu.Unlock()
}

func (n *Node) requestVoteHandler(request RequestVoteRequest) (RequestVoteResponse, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	response := RequestVoteResponse{Term: n.state.CurrentTerm}
	if request.CandidateID == "" || request.CandidateID == n.cfg.ID {
		return response, nil
	}
	if _, known := n.cfg.Peers[request.CandidateID]; !known {
		return response, nil
	}
	if request.Term < n.state.CurrentTerm {
		return response, nil
	}
	if request.Term > n.state.CurrentTerm {
		n.becomeFollowerLocked(request.Term, "")
		if err := saveState(n.cfg.DataDir, n.state); err != nil {
			n.lastError = err.Error()
			return RequestVoteResponse{Term: n.state.CurrentTerm}, err
		}
	}
	if n.state.VotedFor == "" || n.state.VotedFor == request.CandidateID {
		n.state.VotedFor = request.CandidateID
		if err := saveState(n.cfg.DataDir, n.state); err != nil {
			n.lastError = err.Error()
			return RequestVoteResponse{Term: n.state.CurrentTerm}, err
		}
		response.Term = n.state.CurrentTerm
		response.VoteGranted = true
		n.lastError = ""
		n.signalElectionReset()
	}
	return response, nil
}

func (n *Node) appendEntriesHandler(request AppendEntriesRequest) (AppendEntriesResponse, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	response := AppendEntriesResponse{Term: n.state.CurrentTerm}
	if request.LeaderID == "" || request.LeaderID == n.cfg.ID {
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
		if err := saveState(n.cfg.DataDir, n.state); err != nil {
			n.lastError = err.Error()
			return AppendEntriesResponse{Term: n.state.CurrentTerm}, err
		}
	} else {
		n.role = Follower
		n.leaderID = request.LeaderID
	}
	n.signalElectionReset()
	return AppendEntriesResponse{Term: n.state.CurrentTerm, Success: true}, nil
}

func (n *Node) becomeFollowerLocked(term uint64, leaderID string) {
	n.state.CurrentTerm = term
	n.state.VotedFor = ""
	n.role = Follower
	n.leaderID = leaderID
	n.votes = 0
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
