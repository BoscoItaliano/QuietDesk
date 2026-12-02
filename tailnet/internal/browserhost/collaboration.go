package browserhost

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

const textLimit = 4096

type collaboration struct {
	Features     []string `json:"features,omitempty"`
	Feature      string   `json:"feature,omitempty"`
	Action       string   `json:"action"`
	Grant        string   `json:"grant,omitempty"`
	ReceiveFiles bool     `json:"receiveFiles,omitempty"`
	ID           string   `json:"id,omitempty"`
	Size         *int64   `json:"size,omitempty"`
	Offset       *int64   `json:"offset,omitempty"`
	Bytes        []byte   `json:"bytes,omitempty"`
	Text         string   `json:"text,omitempty"`
}

func (s *session) sendCollaboration(msg collaboration) {
	data, err := json.Marshal(msg)
	if err == nil && s.channel.BufferedAmount() <= 64<<10 {
		if s.channel.SendText("collaboration:"+string(data)) == nil {
			return
		}
	}
	s.stop()
}

func (s *session) receiveCollaboration(msg collaboration) {
	if !s.viewing {
		return
	}
	if msg.Action == "hello" && s.features == nil {
		s.features = make(map[string]string)
		var agreed []string
		for _, feature := range []string{"clipboard", "chat", "files", "displays"} {
			if slices.Contains(msg.Features, feature) {
				s.features[feature] = ""
				agreed = append(agreed, feature)
				s.sendCollaboration(collaboration{Action: "available", Feature: feature})
			}
		}
		s.browserReceivesFiles = msg.ReceiveFiles && slices.Contains(agreed, "files")
		audio := slices.Contains(msg.Features, "audio") && s.audio != nil && s.audio.bound.Load()
		if audio {
			s.features["audio"] = ""
			agreed = append(agreed, "audio")
			s.sendCollaboration(collaboration{Action: "available", Feature: "audio"})
		}
		s.emit(event{Type: "collaboration-ready", Features: agreed, ReceiveFiles: s.browserReceivesFiles})
		return
	}
	grant := s.features[msg.Feature]
	if grant != "" && msg.Grant == grant && validCollaborationPayload(msg, true) {
		s.emit(event{Type: "collaboration", Collaboration: &msg})
	}
}

func (s *session) localCollaboration(msg collaboration) {
	grant, supported := s.features[msg.Feature]
	if !s.viewing || !supported {
		return
	}
	switch msg.Action {
	case "permission":
		s.features[msg.Feature] = msg.Grant
		s.sendCollaboration(msg)
	default:
		if grant != "" && msg.Grant == grant && validCollaborationPayload(msg, false) &&
			(msg.Feature != "files" || msg.Action != "offer" || s.browserReceivesFiles) {
			s.sendCollaboration(msg)
		}
	}
}

func collaborationTextLimit(feature string) int {
	if feature == "chat" {
		return 1024
	}
	return textLimit
}

func validCollaborationPayload(msg collaboration, fromBrowser bool) bool {
	if msg.Feature == "audio" {
		return false
	}
	if msg.Feature == "displays" {
		if fromBrowser {
			_, err := strconv.ParseUint(msg.Text, 10, 32)
			return msg.Action == "select" && err == nil
		}
		return msg.Action == "options" && len(msg.Text) <= textLimit
	}
	if msg.Feature != "files" {
		return msg.Action == "text" && len(msg.Text) > 0 && len(msg.Text) <= collaborationTextLimit(msg.Feature)
	}
	if len(msg.ID) != 36 {
		return false
	}
	const maxFile = 1 << 30
	switch msg.Action {
	case "offer":
		return msg.Size != nil && *msg.Size >= 0 && *msg.Size <= maxFile &&
			len(msg.Text) > 0 && len(msg.Text) <= 255 && msg.Text != "." && msg.Text != ".." &&
			!strings.ContainsAny(msg.Text, "/\\:") && strings.IndexFunc(msg.Text, unicode.IsControl) == -1
	case "chunk":
		return msg.Offset != nil && *msg.Offset >= 0 && *msg.Offset <= maxFile &&
			len(msg.Bytes) > 0 && len(msg.Bytes) <= 12<<10
	case "ack":
		return msg.Offset != nil && *msg.Offset >= 0 && *msg.Offset <= maxFile
	case "accept", "finish", "complete", "cancel":
		return true
	default:
		return false
	}
}
