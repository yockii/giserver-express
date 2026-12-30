package aliyun

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/aliyun/aliyun-oss-go-sdk/oss"
)

// probeTimeout 单步网络探测的超时时间
const probeTimeout = 5 * time.Second

// ReadResult 带响应元数据的读取结果
type ReadResult struct {
	Body       io.ReadCloser
	StatusCode int
	Header     http.Header
	Elapsed    time.Duration
}

// ReadStreamDetailed 与 ReadStream 相同，但额外返回状态码、响应头和耗时，用于连通性诊断
func (c *OssClient) ReadStreamDetailed(objectKey string) (*ReadResult, error) {
	start := time.Now()
	result, err := c.Bucket.DoGetObject(&oss.GetObjectRequest{ObjectKey: objectKey}, nil)
	elapsed := time.Since(start)
	if err != nil {
		return nil, err
	}
	return &ReadResult{
		Body:       result.Response.Body,
		StatusCode: result.Response.StatusCode,
		Header:     result.Response.Headers,
		Elapsed:    elapsed,
	}, nil
}

// RequestURL 返回 SDK 实际请求的地址（不含签名参数）
// 借助 SignURL 得到与 SDK 内部一致的主机名与路径规则（自定义域名 / IP / 虚拟主机式）
func (c *OssClient) RequestURL(objectKey string) string {
	signed, err := c.Bucket.SignURL(objectKey, oss.HTTPGet, 60)
	if err != nil {
		return ""
	}
	u, err := url.Parse(signed)
	if err != nil {
		return ""
	}
	// SDK 会将路径中的 / 转义为 %2F，这里还原为可读形式
	return (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path}).String()
}

// ProbeStep 网络探测的单步结果
type ProbeStep struct {
	Step    string        `json:"step"`
	OK      bool          `json:"ok"`
	Detail  string        `json:"detail"`
	Elapsed time.Duration `json:"elapsed"`
}

// Probe 按 SDK 的实际网络路径（直连，不经代理）逐层探测：DNS -> TCP -> TLS（仅 https）
// 某一步失败即停止，仅返回已执行的步骤
func Probe(rawURL string) []ProbeStep {
	var steps []ProbeStep
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return append(steps, ProbeStep{Step: "地址", Detail: "无效的请求地址: " + rawURL})
	}
	host := u.Hostname()
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}

	// DNS
	if net.ParseIP(host) != nil {
		steps = append(steps, ProbeStep{Step: "DNS", OK: true, Detail: "目标为 IP，无需解析"})
	} else {
		start := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
		addrs, err := net.DefaultResolver.LookupHost(ctx, host)
		cancel()
		step := ProbeStep{Step: "DNS", OK: err == nil, Elapsed: time.Since(start)}
		if err != nil {
			step.Detail = fmt.Sprintf("%s 解析失败: %v", host, err)
			return append(steps, step)
		}
		step.Detail = fmt.Sprintf("%s -> [%s]", host, strings.Join(addrs, ", "))
		steps = append(steps, step)
	}

	// TCP
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	dialer := &net.Dialer{Timeout: probeTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(host, port))
	cancel()
	step := ProbeStep{Step: "TCP", OK: err == nil, Elapsed: time.Since(start)}
	if err != nil {
		step.Detail = fmt.Sprintf("%s 连接失败: %v", net.JoinHostPort(host, port), err)
		return append(steps, step)
	}
	defer conn.Close()
	step.Detail = fmt.Sprintf("本地 %s -> 远端 %s", conn.LocalAddr(), conn.RemoteAddr())
	steps = append(steps, step)

	// TLS
	if u.Scheme != "https" {
		return steps
	}
	start = time.Now()
	tlsCtx, tlsCancel := context.WithTimeout(context.Background(), probeTimeout)
	defer tlsCancel()
	tlsConn := tls.Client(conn, &tls.Config{ServerName: host})
	err = tlsConn.HandshakeContext(tlsCtx)
	step = ProbeStep{Step: "TLS", OK: err == nil, Elapsed: time.Since(start)}
	if err != nil {
		step.Detail = "握手失败: " + err.Error()
		return append(steps, step)
	}
	state := tlsConn.ConnectionState()
	step.Detail = fmt.Sprintf("%s %s", tls.VersionName(state.Version), tls.CipherSuiteName(state.CipherSuite))
	if len(state.PeerCertificates) > 0 {
		cert := state.PeerCertificates[0]
		subject := cert.Subject.CommonName
		if len(cert.DNSNames) > 0 {
			subject = strings.Join(cert.DNSNames, ", ")
		}
		step.Detail += fmt.Sprintf(", 证书=%s, 颁发者=%s, 有效期至 %s", subject, cert.Issuer.CommonName, cert.NotAfter.Format("2006-01-02"))
	}
	return append(steps, step)
}

// ErrorInfo OSS 请求错误的详细信息
type ErrorInfo struct {
	StatusCode int    `json:"statusCode,omitempty"`
	Code       string `json:"code,omitempty"`
	Message    string `json:"message,omitempty"`
	RequestID  string `json:"requestId,omitempty"`
	HostID     string `json:"hostId,omitempty"`
	Endpoint   string `json:"endpoint,omitempty"`
	Ec         string `json:"ec,omitempty"`
	Raw        string `json:"raw,omitempty"`
	Hint       string `json:"hint,omitempty"`
}

// errorHints 常见 OSS 错误码的排查建议
var errorHints = map[string]string{
	"NoSuchBucket":               "桶不存在：检查 BucketName 拼写；若确认桶存在，通常是 Endpoint 所在地域与桶不一致（OSS 跨地域访问会报桶不存在），请改用桶所在地域的 Endpoint",
	"AccessDenied":               "无权访问：检查 AccessKeyId/AccessKeySecret 是否正确，对应 RAM 用户/角色是否有该桶的读权限，以及桶 ACL/策略是否有限制",
	"InvalidAccessKeyId":         "AccessKeyId 不存在：检查 AccessKeyId 是否填写正确",
	"SignatureDoesNotMatch":      "签名不匹配：检查 AccessKeySecret 是否正确（注意首尾空格）",
	"NoSuchKey":                  "桶可以访问，但对象不存在：检查对象 Key 是否正确（注意 store 的 path 前缀、大小写、路径分隔符及中文编码）",
	"RequestTimeTooSkewed":       "本机时间与 OSS 服务器时间相差过大（超过 15 分钟），请校准系统时间",
	"InvalidBucketName":          "桶名不合法：仅可包含小写字母、数字和短横线，长度 3~63，且不能以短横线开头或结尾",
	"SecondLevelDomainForbidden": "BucketName 不合法（不能与 Endpoint 的二级域名相同）：请检查 Endpoint 与 BucketName 的配置",
	"PermanentRedirect":          "Endpoint 地域不正确：请使用桶所在地域的 Endpoint",
}

// DescribeError 解析 OSS SDK 返回的错误并给出排查建议
func DescribeError(err error) *ErrorInfo {
	info := &ErrorInfo{Raw: err.Error()}

	var se oss.ServiceError
	if errors.As(err, &se) {
		info.StatusCode = se.StatusCode
		info.Code = se.Code
		info.Message = se.Message
		info.RequestID = se.RequestID
		info.HostID = se.HostID
		info.Endpoint = se.Endpoint
		info.Ec = se.Ec
		hint := errorHints[se.Code]
		if se.Endpoint != "" {
			if hint != "" {
				hint += "；"
			}
			hint += "OSS 提示应使用的 Endpoint: " + se.Endpoint
		}
		if hint == "" {
			hint = "可携带 RequestId 联系阿里云支持排查"
		}
		info.Hint = hint
		return info
	}

	// 非 OSS 返回的错误，属于网络层
	var (
		dnsErr      *net.DNSError
		certErr     *tls.CertificateVerificationError
		unknownAuth x509.UnknownAuthorityError
		netErr      net.Error
	)
	switch {
	case errors.As(err, &dnsErr):
		info.Hint = "域名解析失败：检查 Endpoint 拼写；内网 Endpoint（-internal）仅在同地域的 VPC/经典网络内可用"
	case errors.As(err, &certErr) || errors.As(err, &unknownAuth):
		info.Hint = "TLS 证书校验失败：使用自定义域名时请检查证书链是否完整、是否过期、本机是否信任其根证书"
	case errors.As(err, &netErr) && netErr.Timeout():
		info.Hint = "网络超时：检查出站防火墙/安全组是否放行对应端口"
	default:
		info.Hint = "网络层错误，请结合 DNS/TCP/TLS 探测结果判断"
	}
	return info
}
