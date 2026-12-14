package cfapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	cf "github.com/cloudflare/cloudflare-go/v6"
	"github.com/cloudflare/cloudflare-go/v6/option"
	"github.com/qingchencloud/cftunnel/internal/config"
)

type dnsRecord struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Type    string `json:"type"`
	Content string `json:"content"`
	Proxied bool   `json:"proxied"`
}

func (r dnsRecord) matchesCNAME(name, target string) bool {
	return accessID.MatchString(r.ID) && r.Type == "CNAME" && r.Proxied &&
		strings.EqualFold(strings.TrimSuffix(r.Name, "."), name) &&
		strings.EqualFold(strings.TrimSuffix(r.Content, "."), target)
}

func validateCNAME(zoneID, name, target string) error {
	tunnelID, ok := strings.CutSuffix(target, ".cfargotunnel.com")
	if !accessID.MatchString(zoneID) || config.ValidateAccessHostname(name) != nil ||
		!ok || !accessID.MatchString(tunnelID) || config.ValidateAccessHostname(target) != nil {
		return errors.New("无效的 Cloudflare 区域、域名或隧道 DNS 目标")
	}
	return nil
}

var errRecordNotFound = errors.New("未找到 DNS 记录")

// 显式检查 API 信封；不要把失败的 POST 自动重试，也不要把原始错误内容写进日志。
func (c *Client) dnsRequest(ctx context.Context, method, endpoint string, body, result any) error {
	var envelope struct {
		Success *bool             `json:"success"`
		Errors  []json.RawMessage `json:"errors"`
		Result  json.RawMessage   `json:"result"`
		Info    accessPage        `json:"result_info"`
	}
	err := c.api.Execute(ctx, method, endpoint, body, &envelope, option.WithMaxRetries(0), option.WithRequestTimeout(20*time.Second))
	if err != nil {
		var apiErr *cf.Error
		if errors.As(err, &apiErr) {
			if apiErr.StatusCode == http.StatusNotFound && method == http.MethodGet {
				return errRecordNotFound
			}
			return fmt.Errorf("Cloudflare DNS API 返回 HTTP %d", apiErr.StatusCode)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("Cloudflare DNS API 请求失败，请重新核对记录")
	}
	// Cloudflare 文档中的 DELETE 成功示例仅返回 result.id。
	if (envelope.Success == nil && method != http.MethodDelete) || (envelope.Success != nil && !*envelope.Success) ||
		len(envelope.Errors) != 0 || string(envelope.Result) == "null" || json.Unmarshal(envelope.Result, result) != nil {
		return errors.New("DNS API 未返回成功且完整的确认")
	}
	if records, ok := result.(*[]dnsRecord); ok && (*records == nil ||
		(len(*records) == 0 && (envelope.Info.TotalCount > 0 || envelope.Info.TotalPages > 1))) {
		return errors.New("DNS 查询未能确认记录是否存在")
	}
	return nil
}

// CreateCNAME 只有服务器确认代理已启用，且精确主机和目标均匹配时才接受记录 ID。
func (c *Client) CreateCNAME(ctx context.Context, zoneID, name, target string) (string, error) {
	if err := validateCNAME(zoneID, name, target); err != nil {
		return "", err
	}
	var record dnsRecord
	payload := map[string]any{"type": "CNAME", "name": name, "content": target, "ttl": 1, "proxied": true}
	if err := c.dnsRequest(ctx, http.MethodPost, "zones/"+zoneID+"/dns_records", payload, &record); err != nil {
		return "", fmt.Errorf("创建 CNAME 记录未确认: %w", err)
	}
	if !record.matchesCNAME(name, target) {
		return "", errors.New("Cloudflare 返回的 CNAME、代理状态或目标不符，未接管该记录")
	}
	return record.ID, nil
}

// FindDNSRecord 只需确认精确主机名是否已被占用，绝不接管已有记录。
func (c *Client) FindDNSRecord(ctx context.Context, zoneID, name string) (string, error) {
	if !accessID.MatchString(zoneID) || config.ValidateAccessHostname(name) != nil {
		return "", errors.New("无效的区域或 DNS 主机名")
	}
	var records []dnsRecord
	if err := c.dnsRequest(ctx, http.MethodGet, "zones/"+zoneID+"/dns_records?name.exact="+url.QueryEscape(name), nil, &records); err != nil {
		return "", fmt.Errorf("查询 DNS 记录失败: %w", err)
	}
	for _, record := range records {
		if !strings.EqualFold(strings.TrimSuffix(record.Name, "."), name) || !accessID.MatchString(record.ID) {
			return "", errors.New("DNS 查询结果不完整或与主机名不符")
		}
		return record.ID, nil
	}
	return "", nil
}

// DeleteOwnedCNAME 用持久化 ID 回读并确认名称、代理状态和隧道目标。
// 记录已经变更时不删除；响应丢失后重试时，只有再次确认域名为空才视作已删除。
func (c *Client) DeleteOwnedCNAME(ctx context.Context, zoneID, recordID, hostname, target string) error {
	if err := validateCNAME(zoneID, hostname, target); err != nil {
		return err
	}
	if !accessID.MatchString(recordID) {
		return errors.New("无效的 DNS 记录 ID")
	}
	path := "zones/" + zoneID + "/dns_records/" + recordID
	var record dnsRecord
	if err := c.dnsRequest(ctx, http.MethodGet, path, nil, &record); err != nil {
		if errors.Is(err, errRecordNotFound) {
			id, lookupErr := c.FindDNSRecord(ctx, zoneID, hostname)
			if lookupErr == nil && id == "" {
				return nil
			}
		}
		return fmt.Errorf("无法核实 DNS 记录，未删除: %w", err)
	}
	if record.ID != recordID || !record.matchesCNAME(hostname, target) {
		return errors.New("DNS 记录已变更或不属于该隧道，拒绝删除")
	}
	var removed dnsRecord
	if err := c.dnsRequest(ctx, http.MethodDelete, path, nil, &removed); err != nil {
		return fmt.Errorf("删除 DNS 记录未确认: %w", err)
	}
	if removed.ID != recordID {
		return errors.New("DNS 删除回执与预期记录 ID 不符")
	}
	return nil
}
