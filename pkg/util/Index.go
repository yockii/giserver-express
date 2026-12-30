package util

import (
	"net/url"
	"path/filepath"
	"strings"
)

// SecretMask 接口返回密钥时的占位符；更新时传回该值表示密钥未修改
const SecretMask = "******"

// UnescapeURLPath 对 URL 路径参数做解码（Fiber v2 默认不解码路径参数），解码失败时原样返回
func UnescapeURLPath(s string) string {
	if u, err := url.PathUnescape(s); err == nil {
		return u
	}
	return s
}

// SafeJoin 在 base 下拼接子路径，用于拼接本地文件路径。子路径中不允许出现 .. 段（瓦片路径中不应存在），
// 并再次校验结果仍位于 base 目录内；不满足时返回 false
func SafeJoin(base string, elems ...string) (string, bool) {
	parts := make([]string, 0, len(elems)+1)
	parts = append(parts, base)
	for _, e := range elems {
		if filepath.Separator == '\\' {
			// windows 下反斜杠也是分隔符，统一成 / 以便正确拼接
			e = strings.ReplaceAll(e, "\\", "/")
		}
		if hasParentSegment(e) {
			return "", false
		}
		parts = append(parts, e)
	}
	joined := filepath.Join(parts...)

	absBase, err := filepath.Abs(base)
	if err != nil {
		return "", false
	}
	absJoined, err := filepath.Abs(joined)
	if err != nil {
		return "", false
	}
	if filepath.Separator == '\\' {
		absBase, absJoined = strings.ToLower(absBase), strings.ToLower(absJoined)
	}
	absBase = strings.TrimSuffix(absBase, string(filepath.Separator))
	if absJoined != absBase && !strings.HasPrefix(absJoined, absBase+string(filepath.Separator)) {
		return "", false
	}
	return joined, true
}

// hasParentSegment 路径中是否含有 .. 段（按 / 分段判断）
func hasParentSegment(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

// SnakeString XxYy to xx_yy , XxYY to xx_yy
func SnakeString(s string) string {
	data := make([]byte, 0, len(s)*2)
	j := false
	num := len(s)
	for i := 0; i < num; i++ {
		d := s[i]
		if i > 0 && d >= 'A' && d <= 'Z' && j {
			data = append(data, '_')
		}
		if d != '_' {
			j = true
		}
		data = append(data, d)
	}
	return strings.ToLower(string(data[:]))
}

// MaskSecret 遮盖密钥，仅保留前 4 位和后 2 位；长度不足 8 位时全部遮盖
func MaskSecret(s string) string {
	if len(s) < 8 {
		return strings.Repeat("*", len(s))
	}
	return s[:4] + strings.Repeat("*", 4) + s[len(s)-2:]
}

// CamelString xx_yy to XxYy
func CamelString(s string) string {
	data := make([]byte, 0, len(s))
	j := false
	k := false
	num := len(s) - 1
	for i := 0; i <= num; i++ {
		d := s[i]
		if k == false && d >= 'A' && d <= 'Z' {
			k = true
		}
		if d >= 'a' && d <= 'z' && (j || k == false) {
			d = d - 32
			j = false
			k = true
		}
		if k && d == '_' && num > i && s[i+1] >= 'a' && s[i+1] <= 'z' {
			j = true
			continue
		}
		data = append(data, d)
	}
	return string(data[:])
}
