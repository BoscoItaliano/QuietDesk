package main

import (
	"quietdesk/tailnet/internal/node"
)

type dialFunc = node.DialFunc
type bridge = node.Bridge

var startBridge = node.StartBridge
var listenLoopback = node.ListenLoopback
