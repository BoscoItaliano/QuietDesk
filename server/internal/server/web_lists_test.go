package server

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
)

func checkList(b *browserFixture, path, unit string, total, page, size int) string {
	t := b.f.t
	t.Helper()
	body := b.get(path, http.StatusOK).body
	rows := min(size, total-(page-1)*size)
	pages := max(1, (total+size-1)/size)
	for _, want := range []string{
		fmt.Sprintf("共 %d %s", total, unit),
		fmt.Sprintf("第 %d / %d 页", page, pages),
		fmt.Sprintf("<option selected>%d</option>", size),
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("%s missing %s", path, want)
		}
	}
	if got := strings.Count(body, `<td class="col-actions">`); got != rows {
		t.Fatalf("%s got %d rows, want %d", path, got, rows)
	}
	for _, link := range []struct {
		label   string
		target  int
		enabled bool
	}{
		{"首页", 1, page > 1}, {"上一页", page - 1, page > 1},
		{"下一页", page + 1, page < pages}, {"末页", pages, page < pages},
	} {
		if !link.enabled {
			if !strings.Contains(body, `aria-disabled="true" aria-label="`+link.label+`"`) {
				t.Fatalf("%s: expected disabled %s", path, link.label)
			}
			continue
		}
		href := regexp.MustCompile(`aria-label="` + link.label + `" href="([^"]+)"`).FindStringSubmatch(body)
		if href == nil {
			t.Fatalf("%s: missing %s", path, link.label)
		}
		u, err := url.Parse(html.UnescapeString(href[1]))
		if err != nil || u.Query().Get("page") != strconv.Itoa(link.target) || u.Query().Get("size") != strconv.Itoa(size) {
			t.Fatalf("%s: unexpected %s link %s", path, link.label, href[1])
		}
	}
	return html.UnescapeString(body)
}

func TestWebAccountList(t *testing.T) {
	f := newFixture(t, false)
	f.now.Store(time.Now().Unix())
	b := phaseBrowser(f, phaseAccount(t, f, "list-root", "superadmin"))
	tx, err := f.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for i := 0; i < 264; i++ {
		_, err = tx.Exec(`INSERT INTO accounts(id,username,display_name,password_hash,role,status,created_at,updated_at)
            VALUES(?,?,?,'unused',?,?,1,1)`,
			fmt.Sprintf("00000000-0000-4000-8000-%012d", i), fmt.Sprintf("member-%03d", i), "A&B", []string{"user", "admin"}[i%2], []string{"active", "pending", "disabled"}[i%3])
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		query             string
		total, page, size int
	}{
		{"", 264, 1, 50}, {"&page=2", 264, 2, 50}, {"&page=6", 264, 6, 50}, {"&page=999&size=250", 264, 2, 250},
		{"&page=-2&size=100", 264, 1, 100}, {"&page=x&size=51&role=bad&status=bad", 264, 1, 50},
		{"&role=user", 132, 1, 50}, {"&status=pending", 88, 1, 50}, {"&role=admin&status=disabled&size=20&page=2", 44, 2, 20},
		{"&role=superadmin", 0, 1, 50},
	} {
		body := checkList(b, "/admin/accounts?q=A%26B"+tc.query, "个账号", tc.total, tc.page, tc.size)
		if tc.total == 44 {
			for _, want := range []string{
				"/admin/accounts?page=3&q=A%26B&role=admin&size=20&status=disabled",
				"/admin/devices?account=member-125",
				"/admin/sessions?account=member-125",
				"/admin/audit?account=00000000-0000-4000-8000-000000000125",
			} {
				if !strings.Contains(body, want) {
					t.Errorf("missing %s", want)
				}
			}
		}
	}
}

func TestWebDeviceList(t *testing.T) {
	f := newFixture(t, false)
	f.now.Store(time.Now().Unix())
	owner := phaseAccount(t, f, "list-root", "superadmin")
	b := phaseBrowser(f, owner)
	admin := phaseBrowser(f, phaseAccount(t, f, "list-admin", "admin"))
	uuid := func(i int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", i) }
	tx, err := f.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for i := 0; i < 264; i++ {
		_, err = tx.Exec(`INSERT INTO devices(uuid,account_id,nid,name,platform,os_version,model,app_version,sign_pub,caps_json,created_at,status)
            VALUES(?,?,?,?,?,'','','0.7.3',?,'[]',1,'active')`,
			uuid(i), owner.ID, 100000000+i, fmt.Sprintf("lab-%03d", i), []string{"macos", "windows", "ios", "android"}[i%4], []byte(uuid(i)))
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 44; i++ {
		_, err := f.service.Presence.Report(t.Context(), auth.Actor{AccountID: owner.ID, DeviceUUID: uuid(i)}, wire.PresenceRequest{AppVersion: "0.7.3", Caps: []string{"viewer"}})
		if err != nil {
			t.Fatal(err)
		}
	}
	// Keep a fresh presence observation to prove revoked status takes precedence.
	if _, err := f.db.Exec("UPDATE devices SET status='revoked' WHERE uuid=?", uuid(0)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		query             string
		total, page, size int
	}{
		{"", 264, 1, 50}, {"page=2", 264, 2, 50}, {"page=6", 264, 6, 50}, {"page=999&size=250", 264, 2, 250},
		{"page=0&size=100", 264, 1, 100}, {"page=-1&size=21&online=bad", 264, 1, 50},
		{"platform=macos", 66, 1, 50}, {"online=yes", 43, 1, 50}, {"online=no", 221, 1, 50}, {"online=yes&platform=macos", 10, 1, 50},
		{"online=no&platform=macos&size=20&page=3", 56, 3, 20}, {"q=lab-000&online=no", 1, 1, 50}, {"q=lab-000&online=yes", 0, 1, 50},
	} {
		body := checkList(b, "/admin/devices?"+tc.query, "台设备", tc.total, tc.page, tc.size)
		if strings.Contains(body, "仅显示前 250") {
			t.Error("admin list still capped")
		}
		if tc.query == "" {
			for _, want := range []string{
				"/admin/devices?account=list-root",
				"/admin/sessions?device=100000001",
				"/admin/audit?device=" + uuid(1),
				`name="uuid" value="` + uuid(1) + `"`,
			} {
				if !strings.Contains(body, want) {
					t.Errorf("missing %s", want)
				}
			}
		}
	}
	const path = "/admin/devices?q=lab-0&version=0.7.3&account=list-root&size=20&platform=macos&online=no&page=2"
	body := checkList(b, path, "台设备", 15, 1, 20)
	nodes := regexp.MustCompile(`<a href="(/admin/devices\?[^"]+)"( aria-current="true")?>([^<]+)<span>([0-9]+)</span></a>`).FindAllStringSubmatch(body, -1)
	if len(nodes) != 7 {
		t.Fatalf("got %d filter nodes", len(nodes))
	}
	for _, n := range nodes {
		link, err := url.Parse(n[1])
		if err != nil {
			t.Fatal(err)
		}
		q := link.Query()
		if q.Get("q") != "lab-0" || q.Get("version") != "0.7.3" || q.Get("account") != "list-root" || q.Get("size") != "20" || q.Has("page") {
			t.Fatalf("bad filter link %s", link)
		}
		count, _ := strconv.Atoi(n[4])
		if n[3] == "全部设备" && count != 100 {
			t.Fatalf("all count %d", count)
		}
		if n[2] != "" {
			if count != 15 {
				t.Fatalf("selected %s count %d", n[3], count)
			}
			// Clicking the active node clears that dimension.
			switch n[3] {
			case "macos":
				count = 57
			case "离线":
				count = 25
			default:
				t.Fatalf("unexpected selection %s", n[3])
			}
		}
		checkList(b, n[1], "台设备", count, 1, 20)
	}
	body = checkList(b, "/admin/devices?q=lab&version=0.7.3&account=list-root&size=20&platform=macos&online=no", "台设备", 56, 1, 20)
	if !strings.Contains(body, "/admin/devices?account=list-root&online=no&page=2&platform=macos&q=lab&size=20&version=0.7.3") {
		t.Error("missing filtered next page")
	}
	overview := b.get("/admin", http.StatusOK).body
	if !strings.Contains(overview, "登记</dt><dd>264") || !strings.Contains(overview, "在线</dt><dd>43") {
		t.Error("incorrect overview")
	}
	personal := b.get("/me/devices", http.StatusOK).body
	if strings.Count(personal, `value="rename"`) != 250 || !strings.Contains(personal, "仅显示前 250") || strings.Contains(personal, "lab-000") || strings.Contains(personal, "lab-251") {
		t.Error("personal list changed")
	}
	if !strings.Contains(b.get("/me", http.StatusOK).body, `class="metric">250</p>`) {
		t.Error("personal overview changed")
	}
	if strings.Contains(admin.get("/admin/devices", http.StatusOK).body, "移除并下线") {
		t.Error("unexpected privileged device action")
	}
	phaseRequest(admin, "/admin/devices", url.Values{"uuid": {uuid(1)}, "action": {"remove"}}, http.StatusForbidden)
}
