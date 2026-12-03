package mail

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"
)

type Purpose string

const (
	Verify                    Purpose = "verify"
	Reset                     Purpose = "reset"
	NewDevice                 Purpose = "new-device"
	OrganizationVisit         Purpose = "organization-visit"
	OrganizationAgentOnline   Purpose = "organization-agent-online"
	OrganizationAgentOffline  Purpose = "organization-agent-offline"
	OrganizationOffline       Purpose = "organization-offline"
	OrganizationDiskPressure  Purpose = "organization-disk-pressure"
	OrganizationDiskRecovered Purpose = "organization-disk-recovered"
)

var ErrUnavailable = errors.New("email service is unavailable")

type Sender interface {
	Available() bool
	Send(ctx context.Context, to string, purpose Purpose, payload string) error
}

type Log struct{ Logger *slog.Logger }

func (Log) Available() bool { return false }
func (l Log) Send(_ context.Context, _ string, purpose Purpose, _ string) error {
	if l.Logger != nil {
		l.Logger.Info("email service unavailable", "purpose", purpose)
	}
	return ErrUnavailable
}

type SMTP struct {
	Host        string
	Port        int
	From        string
	Username    string
	Password    string
	ImplicitTLS bool
}

func NewSMTP(config SMTP) (*SMTP, error) {
	if config.Host == "" || strings.ContainsAny(config.Host, "\r\n /") || config.Port < 1 || config.Port > 65535 {
		return nil, errors.New("invalid SMTP host or port")
	}
	from, err := mail.ParseAddress(config.From)
	if err != nil || strings.ContainsAny(config.From, "\r\n") {
		return nil, errors.New("invalid SMTP sender")
	}
	config.From = from.Address
	if (config.Username == "") != (config.Password == "") {
		return nil, errors.New("SMTP username and password must be configured together")
	}
	return &config, nil
}

func (*SMTP) Available() bool { return true }

func (c *SMTP) Send(ctx context.Context, to string, purpose Purpose, payload string) error {
	address, err := mail.ParseAddress(to)
	if err != nil || address.Address != to || strings.ContainsAny(to, "\r\n") {
		return ErrUnavailable
	}
	deadline := time.Now().Add(10 * time.Second)
	if requestDeadline, ok := ctx.Deadline(); ok && requestDeadline.Before(deadline) {
		deadline = requestDeadline
	}
	network := &net.Dialer{Deadline: deadline}
	hostPort := net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
	tlsConfig := &tls.Config{ServerName: c.Host, MinVersion: tls.VersionTLS12}
	var connection net.Conn
	if c.ImplicitTLS {
		connection, err = (&tls.Dialer{NetDialer: network, Config: tlsConfig}).DialContext(ctx, "tcp", hostPort)
	} else {
		connection, err = network.DialContext(ctx, "tcp", hostPort)
	}
	if err != nil {
		return ErrUnavailable
	}
	defer connection.Close()
	if connection.SetDeadline(deadline) != nil {
		return ErrUnavailable
	}
	stop := context.AfterFunc(ctx, func() { _ = connection.Close() })
	defer stop()
	client, err := smtp.NewClient(connection, c.Host)
	if err != nil {
		return ErrUnavailable
	}
	defer client.Close()
	if !c.ImplicitTLS {
		if err := client.StartTLS(tlsConfig); err != nil {
			return ErrUnavailable
		}
	}
	if c.Username != "" && client.Auth(smtp.PlainAuth("", c.Username, c.Password, c.Host)) != nil {
		return ErrUnavailable
	}
	if client.Mail(c.From) != nil || client.Rcpt(to) != nil {
		return ErrUnavailable
	}
	writer, err := client.Data()
	if err != nil {
		return ErrUnavailable
	}
	subject, prompt := "QuietDesk 邮箱验证", "请使用此验证码验证您的邮箱"
	if purpose == Reset {
		subject, prompt = "QuietDesk 重置密码", "请使用此验证码重置您的密码"
	}
	content := fmt.Sprintf("%s：%s\r\n验证码将在 10 分钟后失效。", prompt, payload)
	if purpose == NewDevice {
		subject = "QuietDesk 新设备登录提醒"
		content = "您的账号有一台新设备登录。\r\n" + payload
	}
	switch purpose {
	case OrganizationVisit:
		subject, content = "QuietDesk 组织设备来访", "有连接请求通过组织授权校验，可能仍在等待本机确认。\r\n"+payload
	case OrganizationAgentOnline:
		subject, content = "QuietDesk 受管服务上线", payload
	case OrganizationAgentOffline:
		subject, content = "QuietDesk 受管服务离线", payload
	case OrganizationDiskPressure:
		subject, content = "QuietDesk 组织设备磁盘空间不足", payload
	case OrganizationDiskRecovered:
		subject, content = "QuietDesk 组织设备磁盘空间已恢复", payload
	case OrganizationOffline:
		subject, content = "QuietDesk 组织设备离线", "组织设备已超过心跳有效期。\r\n"+payload
	}
	_, err = fmt.Fprintf(writer, "From: %s\r\nTo: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n%s\r\n", c.From, to, mime.QEncoding.Encode("UTF-8", subject), content)
	closeErr := writer.Close()
	if err != nil || closeErr != nil {
		return ErrUnavailable
	}
	_ = client.Quit()
	return nil
}
