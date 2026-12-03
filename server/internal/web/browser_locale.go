package web

import (
	"errors"
	"net/http"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"strconv"
	"strings"
)

var browserMessages = map[string][2]string{
	"title":               {"浏览器接入", "Browser access"},
	"language":            {"语言", "Language"},
	"system_language":     {"跟随浏览器", "Browser language"},
	"ticket_instructions": {"将此一次性账户票据粘贴到你独立信任的控制器。主机邀请请从本机直接获取。", "Paste this single-use account ticket into a controller you trust independently. Get the invitation directly from the host."},
	"account_ticket":      {"账户票据", "Account ticket"},
	"return":              {"返回浏览器接入目录", "Back to the browser directory"},
	"origin_warning":      {"请核对控制器来源。", "Verify the controller origin."},
	"open_controller":     {"打开网页控制器", "Open the browser controller"},
	"fingerprint":         {"设备申报的指纹", "Fingerprint reported by the device"},
	"revoke":              {"撤销网页会话", "Revoke browser session"},
	"grant":               {"登记临时网页设备并签发账户票据", "Register a temporary browser device and issue an account ticket"},
	"no_targets":          {"暂无开启浏览器接入的账户设备。请先在主机创建邀请。", "No account devices have browser access enabled. Create an invitation on the host first."},
	"request_invalid":     {"网页接入请求格式无效。", "The browser access request is invalid."},
	"session_expired":     {"网页会话已结束或过期，请在主机创建新邀请。", "The browser session ended or expired. Create a new invitation on the host."},
	"ticket_used":         {"网页会话凭据已使用。", "The browser session credential has already been used."},
	"grant_failed":        {"无法签发或撤销网页会话。请检查主机邀请和当前账号授权。", "Could not issue or revoke browser access. Check the host invitation and your account access."},
	"load_failed":         {"无法加载浏览器接入目录，请稍后重试。", "Could not load the browser directory. Try again shortly."},
}

type browserLocale struct {
	Choice string
	Tag    string
}

func selectBrowserLocale(request *http.Request) browserLocale {
	choice := request.URL.Query().Get("lang")
	if choice == "en" || choice == "zh-CN" {
		return browserLocale{choice, choice}
	}
	locale := browserLocale{"system", "zh-CN"}
	bestWeight := 0.0
	for _, value := range request.Header.Values("Accept-Language") {
		for _, preference := range strings.Split(value, ",") {
			tag, weight, hasWeight := strings.Cut(preference, ";")
			base, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(tag)), "-")
			if base != "en" && base != "zh" {
				continue
			}
			q := 1.0
			if hasWeight {
				raw, ok := strings.CutPrefix(strings.TrimSpace(weight), "q=")
				var err error
				q, err = strconv.ParseFloat(raw, 64)
				if !ok || err != nil {
					continue
				}
			}
			if q > bestWeight && q <= 1 {
				bestWeight = q
				locale.Tag = "zh-CN"
				if base == "en" {
					locale.Tag = "en"
				}
			}
		}
	}
	return locale
}

func (l browserLocale) Text(key string) string {
	if l.Tag == "en" {
		return browserMessages[key][1]
	}
	return browserMessages[key][0]
}

func (l browserLocale) grantError(err error) string {
	var failure auth.Failure
	if errors.As(err, &failure) {
		switch failure.Response.Error.Code {
		case wire.CodeBadRequest:
			return l.Text("request_invalid")
		case wire.CodeExpired:
			return l.Text("session_expired")
		case wire.CodeReplay:
			return l.Text("ticket_used")
		}
	}
	return l.Text("grant_failed")
}
