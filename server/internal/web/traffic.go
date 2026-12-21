package web

import (
	"cmp"
	"database/sql"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/dustin/go-humanize"
	protocol "quietdesk/relay"
	"quietdesk/server/internal/relay"
)

type trafficAmount struct {
	Bytes    int64
	Reported bool
}

func (a trafficAmount) Display() string {
	if !a.Reported {
		return "暂无上报"
	}
	return humanize.IBytes(uint64(a.Bytes))
}

type trafficRow struct {
	ID, Name, Kind string
	// Direct is peer-to-peer traffic of public lines; it never crosses a relay or DERP node.
	Relay, Public, Direct, Sessions trafficAmount
}

func (r trafficRow) Total() trafficAmount {
	return trafficAmount{relay.SumUsage(r.Relay.Bytes, r.Public.Bytes), r.Relay.Reported || r.Public.Reported}
}

// Carried adds the direct traffic to what the relays and DERP nodes forwarded.
func (r trafficRow) Carried() trafficAmount {
	total := r.Total()
	return trafficAmount{relay.SumUsage(total.Bytes, relay.SumUsage(r.Direct.Bytes, r.Sessions.Bytes)), total.Reported || r.Direct.Reported || r.Sessions.Reported}
}

type trafficPage struct {
	Group, Account, Node string
	Days, Page, Pages    int
	Previous, Next       string
	Rows                 []*trafficRow
}

// Include registered nodes with no observations as well as usage from removed nodes.
const trafficRecords = `WITH nodes(kind,id,name) AS (
	SELECT 'relay',id,name FROM relay_nodes UNION ALL SELECT 'public',id,name FROM hs_instances
), traffic(kind,node,account,bytes,udp,direct) AS (
	SELECT 'relay',node,account,tcp,udp,0 FROM relay_usage_daily WHERE day BETWEEN ?1 AND ?2
	UNION ALL SELECT 'public',node,account,bytes,0,direct FROM public_derp_usage_daily WHERE day BETWEEN ?1 AND ?2
	UNION ALL SELECT 'session','',account_id,direct_bytes,0,0 FROM account_sessions
 WHERE ?3='account' AND ?5='' AND direct_bytes IS NOT NULL AND ended_at>=?1*86400 AND ended_at<(?2+1)*86400
 UNION ALL SELECT kind,id,NULL,NULL,0,0 FROM nodes WHERE ?3='node' AND ?4=''
)
SELECT t.kind,t.node,coalesce(n.name,t.node),coalesce(t.account,''),coalesce(a.username,'已注销账号'),t.bytes,t.udp,t.direct
FROM traffic t LEFT JOIN accounts a ON t.account=a.id LEFT JOIN nodes n ON t.node=n.id AND t.kind=n.kind
WHERE (?4='' OR instr(lower(a.username||' '||a.id),lower(?4))>0)
AND (?5='' OR instr(lower(t.node||' '||coalesce(n.name,'')),lower(?5))>0)
AND (?6 OR (?3='node' AND ?4='') OR a.role='user' OR a.id IS NULL)`

func (w *Web) traffic(response http.ResponseWriter, request *http.Request, session *Session) {
	query := request.URL.Query()
	data := trafficPage{Group: query.Get("group"), Account: strings.TrimSpace(query.Get("account")),
		Node: strings.TrimSpace(query.Get("node")), Days: 30}
	if data.Group == "" {
		data.Group = "account"
	}
	if value := query.Get("days"); value != "" {
		data.Days, _ = strconv.Atoi(value)
	}
	if data.Group != "account" && data.Group != "node" || data.Days != 1 && data.Days != 7 && data.Days != 30 {
		w.fail(response, request, session, badInput("请选择有效的统计维度和时间范围"))
		return
	}
	today := protocol.UsageDay(w.Clock.Now())
	rows, err := w.DB.QueryContext(request.Context(), trafficRecords, today-int64(data.Days)+1, today, data.Group,
		data.Account, data.Node, session.Account.Role == "superadmin")
	if err != nil {
		w.fail(response, request, session, err)
		return
	}
	defer rows.Close()
	grouped := make(map[string]*trafficRow)
	for rows.Next() {
		var kind, nodeID, nodeName, accountID, username string
		var amount sql.NullInt64
		var udp, direct int64
		if err := rows.Scan(&kind, &nodeID, &nodeName, &accountID, &username, &amount, &udp, &direct); err != nil {
			w.fail(response, request, session, err)
			return
		}
		key, id, name := accountID, accountID, username
		if data.Group == "node" {
			key, id, name = kind+":"+nodeID, nodeID, nodeName
		}
		row := grouped[key]
		if row == nil {
			row = &trafficRow{ID: id, Name: name, Kind: kind}
			grouped[key] = row
			data.Rows = append(data.Rows, row)
		}
		if amount.Valid {
			counter := &row.Relay
			if kind == "public" {
				counter = &row.Public
			} else if kind == "session" {
				counter = &row.Sessions
			}
			counter.Bytes = relay.SumUsage(counter.Bytes, relay.SumUsage(amount.Int64, udp))
			counter.Reported = true
			if kind == "public" {
				row.Direct.Bytes = relay.SumUsage(row.Direct.Bytes, direct)
				row.Direct.Reported = true
			}
		}
	}
	if err := rows.Err(); err != nil {
		w.fail(response, request, session, err)
		return
	}
	slices.SortFunc(data.Rows, func(a, b *trafficRow) int {
		return cmp.Or(cmp.Compare(b.Carried().Bytes, a.Carried().Bytes), cmp.Compare(a.Name, b.Name),
			cmp.Compare(a.ID, b.ID), cmp.Compare(a.Kind, b.Kind))
	})
	data.paginate(query)
	w.render(response, request, http.StatusOK, Page{Title: "流量统计", View: "traffic", Session: session, Data: data})
}

func (p *trafficPage) paginate(query url.Values) {
	const size = 50
	p.Pages = max(1, (len(p.Rows)+size-1)/size)
	page, _ := strconv.Atoi(query.Get("page"))
	p.Page = min(p.Pages, max(1, page))
	start := (p.Page - 1) * size
	p.Rows = p.Rows[start:min(start+size, len(p.Rows))]
	link := func(page int) string {
		query.Set("page", strconv.Itoa(page))
		return "/admin/traffic?" + query.Encode()
	}
	if p.Page > 1 {
		p.Previous = link(p.Page - 1)
	}
	if p.Page < p.Pages {
		p.Next = link(p.Page + 1)
	}
}
