//go:build headscale && (darwin || linux)

package e2e

import (
	"encoding/json"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/headscale"
)

func TestRealHeadscalePolicyCapacity(t *testing.T) {
	if os.Getenv("QUIETDESK_HEADSCALE_CAPACITY_REAL") != "1" {
		t.Skip("opt-in real Headscale capacity benchmark")
	}
	origin, key := os.Getenv("QUIETDESK_HEADSCALE_URL"), os.Getenv("QUIETDESK_HEADSCALE_KEY")
	binary, pid := os.Getenv("QUIETDESK_GRANT_NODE_FIXTURE"), os.Getenv("QUIETDESK_HEADSCALE_CAPACITY_PID")
	if origin == "" || key == "" || binary == "" || pid == "" {
		t.Fatal("use run-account-headscale-checks.sh --capacity")
	}
	baseline := sampleCapacityHeadscale(t, pid)
	f, _ := pinnedAccountFixture(t)
	report, devices := runHeadscaleCapacity(t, f, "real", origin, key, sourceCapacityCount(t, 100))
	defer func() { writeHeadscaleCapacity(t, report) }()
	requireCompleteHeadscaleCapacity(t, report)

	viewer, host := devices[len(devices)-2], devices[len(devices)-1]
	// Keep each enrollment key in the isolated fixture process only long enough for tsnet.
	defer clear(viewer.key)
	defer clear(host.key)
	source := startCapacityNode(t, viewer, binary, origin)
	target := startCapacityNode(t, host, binary, origin)
	report.Grant = observeCapacityGrant(t, origin, key, viewer, host, source, target, report.PolicyRules)
	finished := sampleCapacityHeadscale(t, pid)
	report.UpstreamUsage = &capacityUpstreamUsage{CPUSeconds: finished.CPUSeconds - baseline.CPUSeconds,
		StartRSS: baseline.RSS, EndRSS: finished.RSS}
	report.Method = append(report.Method,
		"Two existing accounts from the measured population each started one actual tsnet node on the private DERP fixture.",
		"Headscale CPU delta and end-point RSS were read from the owned upstream process across setup, enrollment and grant.",
		"Temporary grant is one sample. Time to first successful fresh TCP connection with echo includes session API and overlay policy propagation.")
}

func startCapacityNode(t *testing.T, device capacityDevice, binary, origin string) *rawNode {
	t.Helper()
	if len(device.key) == 0 {
		t.Fatal("no signed enrollment key was retained for the real node")
	}
	name := "qd-" + strconv.Itoa(device.nid)
	node := startRawNode(t, binary, origin, string(device.key), name)
	clear(device.key)
	verified := signedSessionRequest[wire.LineNodeResponse](t, device.client, "/lines/platform/node", wire.LineNodeRequest{IP: node.ip, Hostname: name})
	if !verified.OK || !verified.Verified {
		t.Fatal("real temporary grant node did not receive verified public registration")
	}
	return node
}

func observeCapacityGrant(t *testing.T, origin, key string, viewer, host capacityDevice, source, target *rawNode, rules int) *capacityGrant {
	t.Helper()
	signedSessionRequest[wire.PresenceResponse](t, host.client, "/presence", wire.PresenceRequest{
		Sharing: true, Port: 5908, AppVersion: "0.8.0", Caps: host.client.Device.Caps,
		IDConnect: &wire.IDConnectPresence{Accept: true},
	})
	if source.dial(t, target.ip, 5908) || target.dial(t, source.ip, 5908) {
		t.Fatal("explicit compiled policy permitted a baseline cross-account flow")
	}
	requested := time.Now()
	offer := signedSessionRequest[wire.SessionOffer](t, viewer.client, "/sessions", wire.CreateSessionRequest{Target: host.nid})
	httpMS := milliseconds(time.Since(requested))
	if len(offer.Routes) != 1 || offer.Routes[0].Kind != wire.SessionLine ||
		offer.Routes[0].IP != target.ip || offer.Routes[0].Port != 5908 {
		t.Fatal("temporary authorization did not bind the exact public endpoint")
	}
	for !source.dial(t, target.ip, 5908) {
		if time.Since(requested) >= 15*time.Second {
			t.Fatal("temporary authorization did not yield echo within the existing grant observation bound")
		}
	}
	firstEcho := milliseconds(time.Since(requested))
	if source.dial(t, target.ip, 5909) || target.dial(t, source.ip, 5908) {
		t.Fatal("temporary authorization permitted another port or the reverse direction")
	}
	policy, err := headscale.New(origin, key).Policy(t.Context())
	var document struct{ ACLs []json.RawMessage }
	if err != nil || json.Unmarshal([]byte(policy.Text), &document) != nil || len(document.ACLs) != rules+1 {
		t.Fatal("the measured policy did not gain exactly one active grant")
	}
	ending := time.Now()
	signedSessionRequest[wire.OKResponse](t, viewer.client, "/sessions/"+offer.Session+"/end",
		wire.EndSessionRequest{Result: wire.SessionOK})
	for source.dial(t, target.ip, 5908) {
		if time.Since(ending) >= 15*time.Second {
			t.Fatal("the terminated grant remained routable beyond the existing observation bound")
		}
		time.Sleep(40 * time.Millisecond)
	}
	if source.dial(t, target.ip, 5908) {
		t.Fatal("another fresh flow succeeded after grant deletion")
	}
	revocation := milliseconds(time.Since(ending))
	t.Logf("real overlay grant HTTP %.1f ms, request to echo %.1f ms, end to repeatable denial %.1f ms",
		httpMS, firstEcho, revocation)
	return &capacityGrant{OfferMS: httpMS, FirstEchoMS: firstEcho, RevocationMS: revocation, RuleCount: len(document.ACLs)}
}

type capacityUpstreamSample struct {
	CPUSeconds float64
	RSS        int64
}

func sampleCapacityHeadscale(t *testing.T, pid string) capacityUpstreamSample {
	t.Helper()
	number, err := strconv.Atoi(pid)
	if err != nil || number < 2 {
		t.Fatal("invalid fixture process ID")
	}
	raw, err := exec.CommandContext(t.Context(), "ps", "-p", strconv.Itoa(number), "-o", "rss=", "-o", "time=").Output()
	fields := strings.Fields(string(raw))
	if err != nil || len(fields) != 2 {
		t.Fatal("failed to measure the isolated Headscale process")
	}
	rss, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil || rss <= 0 {
		t.Fatal("could not measure real Headscale resident size")
	}
	cpu := float64(0)
	// Warm fixture runs are short. ps commonly formats CPU as m:ss.ff or hh:mm:ss.
	for _, component := range strings.Split(fields[1], ":") {
		value, err := strconv.ParseFloat(component, 64)
		if err != nil {
			t.Fatal("could not parse Headscale CPU consumption")
		}
		cpu = cpu*60 + value
	}
	return capacityUpstreamSample{CPUSeconds: cpu, RSS: rss * 1024}
}
