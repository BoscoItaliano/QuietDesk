package web

import (
	"net/url"
	"testing"
)

// The filter tree lists every platform that matching devices report, not only
// the platforms that have a minimum-version policy.
func TestDeviceFilterTreeListsReportedPlatforms(t *testing.T) {
	items := []deviceItem{
		{Platform: "macos", Online: true},
		{Platform: "linux", Online: true},
		{Platform: "linux"},
		{Platform: "freebsd"},
	}
	tree := func(platform, online string) devicePage {
		page := devicePage{Admin: true, Platform: platform, Online: online, Pager: pageRequest(url.Values{})}
		counts := deviceCounts{byPlatform: map[string]int{}}
		matched := 0
		for _, item := range items {
			page.Total++
			if counts.match(&page, item) {
				matched++
			}
		}
		page.paginate(matched, counts)
		return page
	}
	count := func(page devicePage, label string) (int, bool) {
		for _, node := range page.Platforms {
			if node.Label == label {
				return node.Count, true
			}
		}
		return 0, false
	}

	all := tree("", "")
	sum := 0
	for _, node := range all.Platforms {
		sum += node.Count
	}
	if sum != all.All.Count || all.All.Count != len(items) {
		t.Errorf("platform counts sum to %d, all devices = %d, want %d", sum, all.All.Count, len(items))
	}
	want := []string{"macos", "windows", "ios", "android", "freebsd", "linux"}
	if len(all.Platforms) != len(want) {
		t.Fatalf("got %d platform nodes, want %d", len(all.Platforms), len(want))
	}
	for i, label := range want {
		if all.Platforms[i].Label != label {
			t.Errorf("node %d = %q, want %q", i, all.Platforms[i].Label, label)
		}
	}
	if n, _ := count(all, "linux"); n != 2 {
		t.Errorf("linux = %d, want 2", n)
	}

	// A platform stays listed with a zero count when the selected state excludes all its devices.
	online := tree("", "yes")
	if n, ok := count(online, "freebsd"); !ok || n != 0 {
		t.Errorf("freebsd under online=yes = %d, listed %v; want 0, listed", n, ok)
	}
	if n, _ := count(online, "linux"); n != 1 {
		t.Errorf("linux under online=yes = %d, want 1", n)
	}

	selected := tree("linux", "")
	for _, node := range selected.Platforms {
		if node.Selected != (node.Label == "linux") {
			t.Errorf("%s selected = %v", node.Label, node.Selected)
		}
		link, err := url.Parse(node.URL)
		if err != nil {
			t.Fatal(err)
		}
		// Selecting again clears the dimension; other nodes switch to their own platform.
		if got := link.Query().Get("platform"); node.Label == "linux" && got != "" || node.Label != "linux" && got != node.Label {
			t.Errorf("%s links to platform=%q", node.Label, got)
		}
	}
	if selected.Pager.Total != 2 || selected.States[0].Count != 1 || selected.States[1].Count != 1 {
		t.Errorf("linux selection: total %d, online %d, offline %d", selected.Pager.Total, selected.States[0].Count, selected.States[1].Count)
	}
}
