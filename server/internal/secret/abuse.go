package secret

func AbuseReportAAD(reportID string) []byte { return []byte("abuse-report:" + reportID) }
