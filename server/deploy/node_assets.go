package deploy

import _ "embed"

//go:embed enroll-node.sh
var NodeInstaller string

//go:embed headscale/config.yaml
var HeadscaleConfig string
