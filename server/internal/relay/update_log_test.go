package relay

import (
	"strings"
	"testing"

	protocol "quietdesk/relay"
)

func TestUpdateLogRecordsChangesOnly(t *testing.T) {
	log := NewUpdateLog()
	log.state("a", "one")
	log.state("a", "one")
	log.state("a", "two")
	log.Add("", "shared")
	log.Add("b", "other")
	got := log.Events("a")
	if len(got) != 3 || got[0].Text != "one" || got[1].Text != "two" || got[2].Text != "shared" {
		t.Fatalf("events = %+v", got)
	}
	for i := 0; i < updateLogLimit+20; i++ {
		log.Add("a", "more")
	}
	if len(log.Events("b")) != 2 || len(log.Events("a")) != updateLogLimit+1 {
		t.Fatalf("limit not applied: %d", len(log.Events("a")))
	}
	log.Forget("a")
	if len(log.Events("a")) != 1 {
		t.Fatal("forgotten node kept its events")
	}
	var missing *UpdateLog
	missing.Add("a", "ignored")
	if len(missing.Events("a")) != 0 {
		t.Fatal("nil log returned events")
	}
}

func TestUpdateDecisionNamesTheRefusal(t *testing.T) {
	var none *UpdateCatalog
	if !strings.Contains(none.decision(Beat{}, true, true, "", false), "更新源") {
		t.Fatal("missing catalog not explained")
	}
	c := &UpdateCatalog{}
	if got := c.decision(Beat{}, true, true, "", false); !strings.Contains(got, "还没有缓存") {
		t.Fatal(got)
	}
	c.envelope = []byte("{}")
	c.release = protocol.RelayRelease{Version: "1.2.0", Artifacts: map[string]protocol.RelayReleaseArtifact{"amd64": {}}}
	beat := Beat{Platform: "linux-amd64", RelayVersion: "1.1.0", ManagedUpdate: true}
	for want, got := range map[string]string{
		"节点已停用":     c.decision(beat, false, true, "", false),
		"自动下发已暂停":   c.decision(beat, true, false, "", false),
		"没有启用托管更新":  c.decision(Beat{Platform: "linux-amd64", RelayVersion: "1.1.0"}, true, true, "", false),
		"linux-arm": c.decision(Beat{Platform: "linux-arm", RelayVersion: "1.1.0", ManagedUpdate: true}, true, true, "", false),
		"正在下线":      c.decision(Beat{Platform: "linux-amd64", RelayVersion: "1.1.0", ManagedUpdate: true, Draining: true}, true, true, "", false),
		"不高于":       c.decision(Beat{Platform: "linux-amd64", RelayVersion: "1.2.0", ManagedUpdate: true}, true, true, "", false),
		"不一致":       c.decision(beat, true, false, "1.1.5", false),
		"自动下发）":     c.decision(beat, true, true, "", true),
		"手动下发）":     c.decision(beat, true, false, "1.2.0", true),
	} {
		if !strings.Contains(got, want) {
			t.Errorf("want %q in %q", want, got)
		}
	}
	if got := beatSummary(Beat{RelayVersion: "1.1.0", UpdateStatus: "download_failed", UpdateDetail: "digest mismatch"}); !strings.Contains(got, "digest mismatch") {
		t.Fatal(got)
	}
}
