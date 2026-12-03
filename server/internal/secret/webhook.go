package secret

func OrganizationWebhookAAD(id, organization string) []byte {
	return []byte("quietdesk organization webhook v1\x00" + organization + "\x00" + id)
}
