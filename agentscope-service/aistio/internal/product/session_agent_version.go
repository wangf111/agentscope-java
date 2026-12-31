package product

import "context"

// resolveSessionSnapshotVersion chooses the snapshot a session should run.
// "latest" follows the agent's current head so definition updates, including
// Bot persona writes, take effect on the next turn. Pinned "version" sessions
// keep the version recorded at creation.
func resolveSessionSnapshotVersion(sess sessionRow, headVersion int) int {
	refType := deref(sess.AgentRefType)
	if (refType == "" || refType == "latest") && headVersion > 0 {
		return headVersion
	}
	if sess.AgentVersion != nil && *sess.AgentVersion > 0 {
		return *sess.AgentVersion
	}
	return 1
}

func (s *Server) sessionSnapshotVersion(ctx context.Context, sess sessionRow, agentOwner string) int {
	headVersion := 0
	if agent, err := s.loadAgent(ctx, agentOwner, sess.AgentID); err == nil {
		headVersion = agent.HeadVersion
	}
	return resolveSessionSnapshotVersion(sess, headVersion)
}
