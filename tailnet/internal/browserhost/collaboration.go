package browserhost

import "encoding/json"

const textLimit = 4096

type collaboration struct {
	Feature string `json:"feature,omitempty"`
	Action  string `json:"action"`
	Grant   string `json:"grant,omitempty"`
	Text    string `json:"text,omitempty"`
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
		s.features = map[string]string{"clipboard": "", "chat": ""}
		for _, feature := range []string{"clipboard", "chat"} {
			s.sendCollaboration(collaboration{Action: "available", Feature: feature})
		}
		s.emit(event{Type: "collaboration-ready"})
		return
	}
	grant := s.features[msg.Feature]
	if grant != "" && msg.Grant == grant && msg.Action == "text" && len(msg.Text) > 0 && len(msg.Text) <= collaborationTextLimit(msg.Feature) {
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
	case "text":
		if grant != "" && msg.Grant == grant && len(msg.Text) > 0 && len(msg.Text) <= collaborationTextLimit(msg.Feature) {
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
