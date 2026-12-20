package web

import (
	"fmt"
	"math"
	"net/url"
	"strconv"
)

// Filters contains only the validated GET fields that survive a size change.
type pagination struct {
	Page, Pages, Size, Total    int
	First, Previous, Next, Last string
	Summary, Label              string
	Filters                     url.Values
}

func pageRequest(query url.Values) pagination {
	page, err := strconv.Atoi(query.Get("page"))
	if err != nil || page < 1 {
		page = 1
	}
	size := 50
	switch query.Get("size") {
	case "20", "50", "100", "250":
		size, _ = strconv.Atoi(query.Get("size"))
	}
	return pagination{Page: page, Size: size}
}

func (p pagination) offset() int {
	// Very large untrusted page numbers must not wrap back to earlier rows.
	if p.Page-1 > math.MaxInt/p.Size {
		return math.MaxInt
	}
	return (p.Page - 1) * p.Size
}

func (p *pagination) finish(path, unit string, total int, filters url.Values) {
	p.Total = total
	p.Pages = max(1, (total+p.Size-1)/p.Size)
	p.Page = min(p.Page, p.Pages)
	p.Summary = fmt.Sprintf("共 %d %s", total, unit)
	p.Label = "列表分页"
	p.Filters = filters
	query := p.query()
	p.links(path, query, p.Page < p.Pages)
}

// Logs have no total (Pages == 0). The extra row only indicates whether
// there is another page. Out-of-range requests keep their original page.
func (p *pagination) finishLog(path string, fetched int, filters url.Values) {
	p.Summary = fmt.Sprintf("本页 %d 条", min(fetched, p.Size))
	p.Label = "日志分页"
	p.Filters = filters
	p.links(path, p.query(), fetched > p.Size)
}

func (p pagination) query() url.Values {
	q := url.Values{"size": {strconv.Itoa(p.Size)}}
	for key := range p.Filters {
		if value := p.Filters.Get(key); value != "" {
			q.Set(key, value)
		}
	}
	return q
}

func (p *pagination) links(path string, query url.Values, more bool) {
	link := func(page int) string {
		query.Set("page", strconv.Itoa(page))
		return path + "?" + query.Encode()
	}
	if p.Page > 1 {
		p.First, p.Previous = link(1), link(p.Page-1)
	}
	if more {
		p.Next = link(p.Page + 1)
		if p.Pages > 0 {
			p.Last = link(p.Pages)
		}
	}
}

// Traffic has fixed-size pages and exposes only the current page's row count.
func (t trafficPage) Pagination() pagination {
	p := pagination{Page: t.Page, Pages: t.Pages, Size: 50, Label: "统计分页", Summary: fmt.Sprintf("本页 %d 条", len(t.Rows))}
	p.links("/admin/traffic", url.Values{"group": {t.Group}, "days": {strconv.Itoa(t.Days)}, "account": {t.Account}, "node": {t.Node}}, p.Page < p.Pages)
	p.Previous, p.Next = t.Previous, t.Next
	return p
}

func filterLink(path, key, value string) string {
	return path + "?" + url.Values{key: {value}}.Encode()
}

type rowLinks struct {
	Manage, Devices, Sessions, Audit string
}

func (a accountItem) Links() rowLinks {
	return rowLinks{
		Manage:   "/admin/accounts/" + url.PathEscape(a.ID),
		Devices:  filterLink("/admin/devices", "account", a.Username),
		Sessions: filterLink("/admin/sessions", "account", a.Username),
		Audit:    filterLink("/admin/audit", "account", a.ID),
	}
}

func (d deviceItem) Links() rowLinks {
	return rowLinks{
		Devices:  filterLink("/admin/devices", "account", d.Username),
		Sessions: filterLink("/admin/sessions", "device", strconv.Itoa(d.NID)),
		Audit:    filterLink("/admin/audit", "device", d.UUID),
	}
}
