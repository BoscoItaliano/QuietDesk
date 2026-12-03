package wire

const ManagedBackupPath = "/managed-machines/backup"

type ManagedBackupRequest struct {
	Version   int64  `json:"version"`
	Target    string `json:"target"`
	Operation string `json:"operation"`
	Snapshot  string `json:"snapshot"`
	Action    string `json:"action"`
	Stage     string `json:"stage"`
	ExpiresAt int64  `json:"expiresAt,omitempty"`
}

type ManagedBackupGrant struct {
	Organization string `json:"organization"`
	Now          int64  `json:"now"`
	ExpiresAt    int64  `json:"expiresAt"`
}
