package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/certimate-go/certimate/pkg/plugin"
)

type accessConfig struct {
	ServerURL string `json:"serverUrl"`
	Token     string `json:"token"`
	UserID    string `json:"userId"`
}

type optionsConfig struct {
	MessagePrefix string `json:"messagePrefix"`
}

func (*server) Process(ctx context.Context, req *plugin.Request, _ *slog.Logger) (*plugin.Result, error) {
	var access accessConfig
	if req.AccessConfigJSON != "" {
		if err := json.Unmarshal([]byte(req.AccessConfigJSON), &access); err != nil {
			return nil, errors.New("invalid notification access configuration")
		}
	}
	var options optionsConfig
	if req.ExtendedConfigJSON != "" {
		if err := json.Unmarshal([]byte(req.ExtendedConfigJSON), &options); err != nil {
			return nil, errors.New("invalid notification config configuration")
		}
	}

	if strings.TrimSpace(access.ServerURL) == "" {
		return nil, errors.New("serverUrl is required")
	}
	if strings.TrimSpace(access.UserID) == "" {
		return nil, errors.New("userId is required")
	}

	if err := notify(ctx, access, options, req.Notify.Subject, req.Notify.Message); err != nil {
		return nil, err
	}
	return &plugin.Result{Notify: &plugin.NotifyResult{}}, nil
}

func notify(ctx context.Context, access accessConfig, options optionsConfig, subject, message string) error {
	endpoint, err := parseURL(access.ServerURL)
	if err != nil {
		return err
	}
	userID, err := strconv.ParseInt(access.UserID, 10, 64)
	if err != nil || userID <= 0 {
		return errors.New("QQ user ID must be a positive integer")
	}
	headers := http.Header{}
	if access.Token != "" {
		headers.Set("Authorization", "Bearer "+access.Token)
	}
	text := subject + "\n" + message
	if options.MessagePrefix != "" {
		text = options.MessagePrefix + " " + text
	}
	body, err := sendJSON(ctx, endpoint.JoinPath("send_private_msg").String(), headers, map[string]any{
		"user_id": userID, "message": text, "auto_escape": true,
	})
	if err != nil {
		return err
	}
	var response struct {
		Status  string `json:"status"`
		RetCode *int   `json:"retcode"`
	}
	if err := json.Unmarshal(body, &response); err != nil || response.Status != "ok" || response.RetCode == nil || *response.RetCode != 0 {
		return errors.New("CQHTTP rejected the message")
	}
	return nil
}

func sendJSON(ctx context.Context, endpoint string, headers http.Header, payload any) ([]byte, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, errors.New("failed to encode notification")
	}
	return send(ctx, http.MethodPost, endpoint, "application/json", bytes.NewReader(body), headers)
}

var client = &http.Client{
	Timeout: 15 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func send(ctx context.Context, method, endpoint, contentType string, body io.Reader, headers http.Header) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, errors.New("invalid notification URL")
	}
	for name, values := range headers {
		request.Header[name] = values
	}
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}

	response, err := client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("request to provider failed")
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("provider returned HTTP %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	if err != nil {
		return nil, errors.New("failed to read provider response")
	}
	return data, nil
}

func parseURL(raw string) (*url.URL, error) {
	endpoint, err := url.Parse(raw)
	if err != nil || (endpoint.Scheme != "http" && endpoint.Scheme != "https") ||
		endpoint.Hostname() == "" || endpoint.User != nil || endpoint.Fragment != "" {
		return nil, errors.New("notification URL must be an HTTP or HTTPS URL without user information or a fragment")
	}
	return endpoint, nil
}
