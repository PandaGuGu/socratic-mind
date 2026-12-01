package httpapi

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"strconv"
	"strings"
	"unicode/utf8"
)

// 口令摘要用 PBKDF2-HMAC-SHA256。
//
// 不引第三方库：标准库有 HMAC 与 SHA-256，PBKDF2 只是把一个 PRF 迭代若干次，
// 自己写二十行比多一条依赖更好维护。参数与 Java 版一致（12 万次、16 字节盐、32 字节密钥），
// 这样同一个库里的口令摘要两边都能校验。
const (
	pbkdfIterations = 120_000
	pbkdfSaltBytes  = 16
	pbkdfKeyBytes   = 32
	pbkdfScheme     = "pbkdf2-sha256"
)

// hashPassword 生成 pbkdf2-sha256$迭代数$盐$密钥。
func hashPassword(raw string) string {
	salt := make([]byte, pbkdfSaltBytes)
	if _, err := rand.Read(salt); err != nil {
		panic("随机数生成失败：" + err.Error())
	}
	key := pbkdf2SHA256([]byte(raw), salt, pbkdfIterations, pbkdfKeyBytes)
	return pbkdfScheme + "$" + strconv.Itoa(pbkdfIterations) + "$" +
		base64.StdEncoding.EncodeToString(salt) + "$" + base64.StdEncoding.EncodeToString(key)
}

// HashPasswordForSeed 供启动时播种管理员使用：与注册走同一套摘要，不另开一条路径。
func HashPasswordForSeed(raw string) string { return hashPassword(raw) }

// checkPassword 校验口令。任何格式问题都当作"不匹配"，不把内部细节吐给调用方。
func checkPassword(raw, stored string) bool {
	if raw == "" || stored == "" {
		return false
	}
	parts := strings.Split(stored, "$")
	if len(parts) != 4 || parts[0] != pbkdfScheme {
		return false
	}
	iterations, err := strconv.Atoi(parts[1])
	if err != nil || iterations < 1 || iterations > 5_000_000 {
		return false
	}
	salt, err := base64.StdEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	expected, err := base64.StdEncoding.DecodeString(parts[3])
	if err != nil {
		return false
	}
	actual := pbkdf2SHA256([]byte(raw), salt, iterations, len(expected))
	return subtle.ConstantTimeCompare(expected, actual) == 1
}

// acceptablePassword 是注册与改口令的共同门槛。
func acceptablePassword(raw string) bool {
	if utf8.RuneCountInString(strings.TrimSpace(raw)) < 8 {
		return false
	}
	return len([]byte(raw)) <= 256
}

// pbkdf2SHA256 是 RFC 8018 的 PBKDF2，PRF 固定为 HMAC-SHA256。
func pbkdf2SHA256(password, salt []byte, iterations, keyLen int) []byte {
	hashLen := sha256.Size
	blocks := (keyLen + hashLen - 1) / hashLen
	out := make([]byte, 0, blocks*hashLen)
	var counter [4]byte
	for i := 1; i <= blocks; i++ {
		binary.BigEndian.PutUint32(counter[:], uint32(i))
		mac := hmac.New(sha256.New, password)
		mac.Write(salt)
		mac.Write(counter[:])
		u := mac.Sum(nil)
		t := make([]byte, len(u))
		copy(t, u)
		for n := 1; n < iterations; n++ {
			mac = hmac.New(sha256.New, password)
			mac.Write(u)
			u = mac.Sum(nil)
			for k := range t {
				t[k] ^= u[k]
			}
		}
		out = append(out, t...)
	}
	return out[:keyLen]
}

// displayName 用邮箱前缀当默认称呼，最多 32 字。
func displayName(given, email string) string {
	if strings.TrimSpace(given) != "" {
		name := strings.TrimSpace(given)
		if r := []rune(name); len(r) > 32 {
			return string(r[:32])
		}
		return name
	}
	if at := strings.Index(email, "@"); at > 0 {
		return email[:at]
	}
	return "我"
}

// randomSuffix 生成 12 位十六进制随机串（账号 id 用）。
func randomSuffix() string {
	buf := make([]byte, 6)
	if _, err := rand.Read(buf); err != nil {
		panic("随机数生成失败：" + err.Error())
	}
	return hex.EncodeToString(buf)
}

// sha256Hex 是分享令牌与 sid 的摘要。
func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
