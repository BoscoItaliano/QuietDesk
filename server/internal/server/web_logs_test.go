package server

import (
	"encoding/csv"
	"fmt"
	"html"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

func logLink(body, label string) string {
	m := regexp.MustCompile(`aria-label="` + label + `" href="([^"]+)"`).FindStringSubmatch(body)
	if m == nil {
		return ""
	}
	return html.UnescapeString(m[1])
}

// Follow the rendered links, checking order, page boundaries and filter retention.
func walkLog(b *browserFixture, path string, filters url.Values, pattern string, want []string) {
	t := b.f.t
	t.Helper()
	rows := regexp.MustCompile(pattern)
	next := path + "?" + filters.Encode()
	for page := 1; next != ""; page++ {
		if page > 10 {
			t.Fatalf("%s: pagination did not terminate", path)
		}
		body := b.get(next, http.StatusOK).body
		_, pager, found := strings.Cut(body, `<nav class="pagination"`)
		if !found || strings.Contains(pager, `name="page"`) {
			t.Fatalf("%s: missing pager or page retained on size change", path)
		}
		for k := range filters {
			if k != "size" && !strings.Contains(pager, `type="hidden" name="`+k+`" value="`+filters.Get(k)+`"`) {
				t.Fatalf("%s: missing %s on size change", path, k)
			}
		}
		matches := rows.FindAllStringSubmatch(body, -1)
		n := min(len(want), 20)
		if len(matches) != n || !strings.Contains(body, fmt.Sprintf("本页 %d 条", n)) || !strings.Contains(body, fmt.Sprintf("第 %d 页", page)) || logLink(body, "末页") != "" {
			t.Fatalf("%s page %d: got %d records, want %d", path, page, len(matches), n)
		}
		for i, m := range matches {
			if m[1] != want[i] {
				t.Fatalf("%s page %d row %d: got %q, want %q", path, page, i, m[1], want[i])
			}
		}
		want = want[n:]
		next = logLink(body, "下一页")
		if (next == "") != (len(want) == 0) {
			t.Fatalf("%s page %d: unexpected next link %q", path, page, next)
		}
		if next != "" {
			u, err := url.Parse(next)
			if err != nil || u.Path != path || u.Query().Get("page") != strconv.Itoa(page+1) {
				t.Fatalf("invalid link %q", next)
			}
			q := u.Query()
			q.Del("page")
			if q.Encode() != filters.Encode() {
				t.Fatalf("filters changed in %q", next)
			}
		}
	}
}

func checkLogBounds(b *browserFixture, path, empty string) {
	t := b.f.t
	t.Helper()
	for _, size := range []int{0, 19, 20, 50, 100, 250, 251} {
		selected := size
		if size != 20 && size != 50 && size != 100 && size != 250 {
			selected = 50
		}
		body := b.get(fmt.Sprintf("%s?size=%d&page=-1", path, size), http.StatusOK).body
		if !strings.Contains(body, fmt.Sprintf("<option selected>%d</option>", selected)) || !strings.Contains(body, "第 1 页") || logLink(body, "上一页") != "" {
			t.Fatalf("bad first page, %s size %d", path, size)
		}
	}
	body := b.get(path+"?page="+strconv.Itoa(math.MaxInt)+"&size=20", http.StatusOK).body
	if !strings.Contains(body, empty) || !strings.Contains(body, "本页 0 条") || logLink(body, "上一页") != path+"?page="+strconv.Itoa(math.MaxInt-1)+"&size=20" || logLink(body, "首页") != path+"?page=1&size=20" || logLink(body, "下一页") != "" {
		t.Fatalf("bad out-of-range page for %s", path)
	}
}

func TestWebSessionLog(t *testing.T) {
	f := newFixture(t, false)
	now := time.Now().Unix()
	f.now.Store(now)
	root := phaseBrowser(f, phaseAccount(t, f, "logs-root", "superadmin"))
	op := phaseAccount(t, f, "logs-admin", "admin")
	admin := phaseBrowser(f, op)
	owner := phaseAccount(t, f, "logs-user", "user")
	personal := phaseBrowser(f, owner)
	peer := phaseAccount(t, f, "logs-peer", "user")
	var all, filtered []string
	for i := 0; i < 63; i++ {
		viewer, state, result := owner.ID, "ended", "ok"
		if i == 60 || i == 62 {
			viewer = op.ID
		}
		if i > 60 {
			state, result = "active", ""
		}
		opsWrite(t, f, `INSERT INTO sessions(id,viewer_device,viewer_account,viewer_nid,viewer_epoch,
 host_device,host_account,host_nid,host_epoch,state,result,created_at,expires_at)
 VALUES(?,?,?,234567891,1,?,?,?,1,?,?,?,?)`,
			fmt.Sprintf("log-%d", i), fmt.Sprintf("v%d", i), viewer, fmt.Sprintf("h%d", i), peer.ID, 123456000+i, state, result, now-int64(i), now+3600)
		id := fmt.Sprintf("123 456 %03d", i)
		if i < 60 {
			filtered = append(filtered, id)
		}
		if i > 60 {
			all = append(all, id)
		}
	}
	all = append(all, filtered...)
	all = append(all, "123 456 060")
	mine := append([]string{"123 456 061"}, filtered...)
	const path = "/admin/sessions"
	const pattern = `>(123 456 [0-9]{3})<`
	walkLog(root, path, url.Values{"size": {"20"}}, pattern, all)
	walkLog(personal, "/me/sessions", url.Values{"size": {"20"}}, pattern, mine)
	walkLog(root, path, url.Values{
		"size": {"20"}, "account": {owner.Username}, "device": {"234567891"},
		"from": {"2020-01-01"}, "to": {"2099-01-01"}, "result": {"ok"},
	}, pattern, filtered)
	body := admin.get(path, http.StatusOK).body
	if !strings.Contains(body, `name="id" value="log-61"`) || strings.Contains(body, `name="id" value="log-62"`) {
		t.Fatal("unexpected ordinary administrator end action")
	}
	checkLogBounds(root, path, "没有匹配的连接记录")
	checkLogBounds(personal, "/me/sessions", "没有匹配的连接记录")
}

func TestWebAuditLog(t *testing.T) {
	f := newFixture(t, false)
	now := time.Now().Unix()
	f.now.Store(now)
	b := phaseBrowser(f, phaseAccount(t, f, "logs-root", "superadmin"))
	const path = "/admin/audit"
	filters := url.Values{"q": {"log.test"}, "actor": {"actor-5"}, "account": {"account-5"}, "device": {"device-5"}, "ip": {"192.0.2.5"}}
	var want []string
	// Five near matches each miss just one filter.
	for i := 0; i < 65; i++ {
		fields := []string{"log.test", "actor-5", "account-5", "device-5", "192.0.2.5"}
		if i >= 60 {
			fields[i-60] = "other"
		}
		action := fmt.Sprintf("%s.%03d", fields[0], i)
		if i < 60 {
			want = append(want, action)
		}
		detail := `{"text":"<tag>&"}`
		if i == 1 {
			detail = "invalid <&"
		}
		opsWrite(t, f, `INSERT INTO audit(at,actor_kind,action,actor_id,account_id,target,ip,detail_json)
 VALUES(?,'admin',?,?,?,?,?,?)`, now-int64(i), action, fields[1], fields[2], fields[3], fields[4], detail)
	}
	for k, v := range filters {
		query := url.Values{k: v, "size": {"100"}}
		body := b.get(path+"?"+query.Encode(), http.StatusOK).body
		if !strings.Contains(body, "本页 64 条") {
			t.Fatalf("wrong %s filter", k)
		}
	}
	filters.Set("size", "20")
	walkLog(b, path, filters, `<code class="code-pill"[^>]*>(log\.test\.\d+)</code>`, want)
	body := b.get(path+"?"+filters.Encode(), http.StatusOK).body
	if !strings.Contains(body, "&lt;tag&gt;&amp;") || !strings.Contains(body, ">invalid &lt;&amp;</pre>") || strings.Contains(body, "<tag>") {
		t.Fatal("audit detail escaping")
	}
	checkLogBounds(b, path, "没有符合条件的审计记录")
	filters.Set("page", "3")
	filters.Set("format", "csv")
	export := b.get(path+"?"+filters.Encode(), http.StatusOK)
	records, err := csv.NewReader(strings.NewReader(export.body)).ReadAll()
	if err != nil || len(records) != 61 || records[1][3] != want[0] || records[60][3] != want[59] || records[1][6] != `{"text":"<tag>&"}` {
		t.Fatalf("unexpected CSV rows %d, %v", len(records), err)
	}
	opsWrite(t, f, `WITH RECURSIVE seq(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n<10001)
 INSERT INTO audit(at,actor_kind,actor_id,action,target,ip,detail_json) SELECT n,'admin','','bulk.test','','','{}' FROM seq`)
	export = b.get(path+"?q=bulk.test&format=csv&page=3&size=20", http.StatusOK)
	records, err = csv.NewReader(strings.NewReader(export.body)).ReadAll()
	if err != nil || len(records) != 10001 || records[1][0] != "10001" || records[10000][0] != "2" {
		t.Fatalf("CSV cap: rows %d, %v", len(records), err)
	}
}

func TestWebAccountSessionLog(t *testing.T) {
	f := newFixture(t, false)
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC).Unix()
	f.now.Store(now)
	root := phaseBrowser(f, phaseAccount(t, f, "logs-root", "superadmin"))
	owner := phaseAccount(t, f, "logs-user", "user")
	peer := phaseAccount(t, f, "logs-peer", "user")
	personal := phaseBrowser(f, owner)
	for i, name := range []string{"主控电脑", "被控电脑", "私密设备", "其他设备"} {
		account := owner.ID
		if i >= 2 {
			account = peer.ID
		}
		opsWrite(t, f, `INSERT INTO devices(uuid,account_id,nid,name,platform,model,app_version,os_version,sign_pub,caps_json,created_at)
 VALUES(?,?,?,?,'mac','','','',X'01','{}',1)`, name, account, 234567890+i, name)
	}
	opsWrite(t, f, `INSERT INTO account_sessions(account_id,viewer_device,host_device,route,result,started_at,ended_at,viewer_started_at,host_started_at,received_at)
 VALUES(?,'主控电脑','被控电脑','publicDirect','denied',?,?,?,NULL,?),
 (?,'私密设备','其他设备','line','failed',?,?,NULL,?,?)`, owner.ID, now-10, now, now-10, now, peer.ID, now-40, now, now-40, now)
	opsWrite(t, f, "UPDATE account_sessions SET bytes=2048,direct_bytes=512 WHERE account_id=?", owner.ID)
	const trafficTitle = `title="共 2048 字节，其中直连 512 字节">2.0 KiB`
	var all, mine []string
	for i := 0; i < 23; i++ {
		opsWrite(t, f, `INSERT INTO sessions(id,viewer_device,viewer_account,viewer_nid,viewer_epoch,host_device,host_account,host_nid,host_epoch,state,result,created_at,expires_at)
 VALUES(?,'主控电脑',?,234567890,1,'私密设备',?,?,1,'ended','ok',?,?)`, fmt.Sprint(i), owner.ID, peer.ID, 123456000+i, now-int64(i), now)
		if i == 10 {
			all = append(all, "234 567 891")
		}
		all = append(all, fmt.Sprintf("123 456 %03d", i))
	}
	mine = append(mine, all...)
	all = append(all, "234 567 893")
	const path = "/admin/sessions"
	const pattern = `>(123 456 [0-9]{3}|234 567 89[13])<`
	walkLog(root, path, url.Values{"size": {"20"}}, pattern, all)
	walkLog(personal, "/me/sessions", url.Values{"size": {"20"}}, pattern, mine)
	walkLog(root, path, url.Values{"size": {"20"}, "kind": {"id"}}, pattern, append(append([]string{}, mine[:10]...), mine[11:]...))
	for _, q := range []string{"account=" + owner.Username, "account=" + owner.ID, "device=234567890", "device=234567891", "result=denied", "from=2026-12-21&to=2026-12-21"} {
		body := root.get(path+"?kind=account&"+q, http.StatusOK).body
		if !strings.Contains(body, ">流量<") || !strings.Contains(body, trafficTitle) || !strings.Contains(body, ">公网直连<") || !strings.Contains(body, ">已拒绝<") || !strings.Contains(body, ">同账号<") || strings.Contains(body, ">设备 ID</span>") || !strings.Contains(body, "重置") {
			t.Fatalf("account filter %s", q)
		}
		if !strings.HasPrefix(q, "from") && strings.Contains(body, ">组网线路<") {
			t.Fatalf("peer leaked for %s", q)
		}
	}
	for _, q := range []string{"result=bad_secret", "to=2026-12-20", "from=2026-12-22", "device=999999999", "account=absent"} {
		if !strings.Contains(root.get(path+"?kind=account&"+q, http.StatusOK).body, "没有匹配的连接记录") {
			t.Fatalf("unexpected match %s", q)
		}
	}
	root.get(path+"?kind=other", http.StatusBadRequest)
	body := personal.get("/me/sessions", http.StatusOK).body
	for _, label := range []string{">流量<", trafficTitle, "主控电脑", "被控电脑", "对方设备", "同账号", "公网直连", "已拒绝", "10 秒", ">设备 ID<"} {
		if !strings.Contains(body, label) {
			t.Errorf("missing %s", label)
		}
	}
	if strings.Contains(body, "私密设备") || strings.Contains(body, "组网线路") {
		t.Fatal("exposed peer data")
	}
	if body = root.get("/admin", http.StatusOK).body; !strings.Contains(body, `今日会话</h2><p class="metric">25</p>`) || !strings.Contains(body, `今日会话失败</h2><p class="metric">2</p>`) {
		t.Fatal("incorrect session totals")
	}
}
