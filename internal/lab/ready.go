package lab

import "context"

func (c *Cluster) WaitReady(ctx context.Context) error {
	_, err := c.await(ctx, func(state State) bool {
		leader := state.leader()
		if leader == "" {
			return false
		}
		for _, member := range state.Members {
			if member.Role == "" || !member.Running {
				return false
			}
		}
		_, err := c.kv(ctx, leader, "EXISTS", "lab/readiness", "")
		return err == nil
	})
	return err
}
