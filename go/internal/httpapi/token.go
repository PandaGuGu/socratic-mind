package httpapi

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
)

// Identity 是一次请求解析出来的身份：设备 id 必有，账号 id 可空。
//
// Epoch 只对账号令牌有意义：它必须等于账号当前的 token_epoch，
// 否则说明这枚令牌签发于改口令/退出其他设备之前，应当失效。
type Identity struct {
	UserID    string
	AccountID string
	Epoch     int
}

// HasAccount 判断是否登录身份。
func (i Identity) HasAccount() bool { return i.AccountID != "" }

// ErrBadToken 表示令牌缺失、格式错误或签名不符。调用方一律当作未登录处理。
var ErrBadToken = errors.New("缺少或无效的身份令牌")

// Tokens 是 HMAC 签名的身份令牌，与 Java 的 UserTokenService 完全同格式：
//
//	v1.<b64(userId)>.<sig>                  设备令牌
//	v2.<b64(userId|accountId|epoch)>.<sig>   账号令牌
//
// 两个 id 都签进账号令牌：设备 id 决定"这一轮记在哪台设备名下"，
// 账号 id 决定"还能看到哪些会话"。只签账号会让退出登录后的会话从本机消失。
type Tokens struct {
	secret []byte
}

// NewTokens 建签发器。密钥少于 16 字节直接拒绝——宁可起不来，也不要弱密钥。
func NewTokens(secret string) (*Tokens, error) {
	raw := []byte(secret)
	if len(raw) < 16 {
		return nil, errors.New("PSYCH_USER_SECRET 至少需要 16 字节")
	}
	return &Tokens{secret: raw}, nil
}

// NewUserID 生成匿名身份：u- 加 16 位十六进制，不可枚举。
func (t *Tokens) NewUserID() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		panic("随机数生成失败：" + err.Error())
	}
	return "u-" + hex.EncodeToString(buf)
}

// Issue 签发设备令牌。
func (t *Tokens) Issue(userID string) string {
	return t.sign("v1", b64([]byte(userID)))
}

// IssueAccount 签发账号令牌：设备 id、账号 id 与代数一起签，三者都不可单独篡改。
func (t *Tokens) IssueAccount(userID, accountID string, epoch int) string {
	payload := userID + "|" + accountID + "|" + itoa(epoch)
	return t.sign("v2", b64([]byte(payload)))
}

// Verify 校验令牌；任何格式错误、签名不符都返回 ErrBadToken。
func (t *Tokens) Verify(token string) (Identity, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return Identity{}, ErrBadToken
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return Identity{}, ErrBadToken
	}
	version := parts[0]
	if version != "v1" && version != "v2" {
		return Identity{}, ErrBadToken
	}
	// 用常量时间比较，避免逐字节比对泄漏签名前缀。
	expected := t.hmac(version + "." + parts[1])
	if !hmac.Equal([]byte(expected), []byte(parts[2])) {
		return Identity{}, ErrBadToken
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return Identity{}, ErrBadToken
	}
	decoded := string(raw)
	if decoded == "" {
		return Identity{}, ErrBadToken
	}
	if version == "v1" {
		return Identity{UserID: decoded}, nil
	}
	fields := strings.SplitN(decoded, "|", 3)
	if len(fields) < 2 || fields[0] == "" || fields[1] == "" {
		return Identity{}, ErrBadToken
	}
	epoch := 0
	if len(fields) == 3 {
		n := 0
		for _, r := range fields[2] {
			if r < '0' || r > '9' {
				return Identity{}, ErrBadToken
			}
			n = n*10 + int(r-'0')
		}
		epoch = n
	}
	return Identity{UserID: fields[0], AccountID: fields[1], Epoch: epoch}, nil
}

func (t *Tokens) sign(version, payload string) string {
	return version + "." + payload + "." + t.hmac(version+"."+payload)
}

func (t *Tokens) hmac(payload string) string {
	mac := hmac.New(sha256.New, t.secret)
	mac.Write([]byte(payload))
	return b64(mac.Sum(nil))
}

func b64(raw []byte) string { return base64.RawURLEncoding.EncodeToString(raw) }

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [12]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
