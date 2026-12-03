package secret

func OrganizationArchiveAAD(source, organization string) []byte {
	return []byte("quietdesk event archive v1\x00" + organization + "\x00" + source)
}
