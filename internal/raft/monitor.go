package raft

import (
	"sort"
	"sync"
	"time"
)

// Member contains a live sample from a configured RPC endpoint.
type Member struct {
	ID      string  `json:"id"`
	Address string  `json:"address"`
	Online  bool    `json:"online"`
	Status  *Status `json:"status,omitempty"`
}

type ClusterView struct {
	At        time.Time `json:"at"`
	Observer  string    `json:"observer"`
	Members   []Member  `json:"members"`
	Reachable int       `json:"reachable"`
	Majority  int       `json:"majority"`
}

func (r *rpcService) Inspect(_ struct{}, reply *Status) error {
	*reply = r.node.Status()
	return nil
}

func (n *Node) ClusterView() ClusterView {
	local := n.Status()
	members := []Member{{ID: local.ID, Address: n.Address(), Online: true, Status: &local}}
	for id, address := range n.cfg.Peers {
		members = append(members, Member{ID: id, Address: address})
	}
	var wg sync.WaitGroup
	for i := 1; i < len(members); i++ {
		wg.Add(1)
		go func(m *Member) {
			defer wg.Done()
			var s Status
			if rpcCall(m.Address, "Raft.Inspect", struct{}{}, &s, n.cfg.RPCTimeout) == nil && s.ID == m.ID {
				m.Online = true
				m.Status = &s
			}
		}(&members[i])
	}
	wg.Wait()
	sort.Slice(members, func(i, j int) bool { return members[i].ID < members[j].ID })
	view := ClusterView{At: time.Now().UTC(), Observer: local.ID, Members: members, Majority: len(members)/2 + 1}
	for _, m := range members {
		if m.Online {
			view.Reachable++
		}
	}
	return view
}
