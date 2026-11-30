package secret

// RelayUsageKeyAAD binds a stored relay report key to its node identifier.
func RelayUsageKeyAAD(nodeID string) []byte {
	return []byte("quietdesk relay usage key v1\x00" + nodeID)
}
