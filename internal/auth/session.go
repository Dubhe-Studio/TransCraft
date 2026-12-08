package auth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// ErrInvalidState 表示会话令牌、验证码或 OAuth 防伪状态不存在或已失效。
var ErrInvalidState = errors.New("凭证或状态无效")

// SessionStore 定义登录令牌、邮箱验证码及 OAuth 一次性状态的缓存契约。
type SessionStore interface {
	// CreateSession 为指定用户签发随机不透明令牌并设置有效期。
	CreateSession(ctx context.Context, userID uint64, ttl time.Duration) (string, error)
	// GetSessionUserID 验证令牌并返回关联的用户主键 ID。
	GetSessionUserID(ctx context.Context, token string) (uint64, error)
	// DeleteSession 注销单条会话令牌。
	DeleteSession(ctx context.Context, token string) error
	// DeleteUserSessions 注销指定用户除 exceptToken 外的其余有效会话（exceptToken 为空时全部注销）。
	DeleteUserSessions(ctx context.Context, userID uint64, exceptToken string) error
	// SaveEmailCode 暂存邮箱对应的 6 位数字验证码及过期时间。
	SaveEmailCode(ctx context.Context, email, code string, ttl time.Duration) error
	// VerifyAndConsumeEmailCode 校验邮箱验证码；仅在校验通过后立即删除防重放。
	VerifyAndConsumeEmailCode(ctx context.Context, email, code string) (bool, error)
	// SaveOAuthState 保存 GitHub Web OAuth 的一次性防伪 state 与回跳路径。
	SaveOAuthState(ctx context.Context, state, redirectPath string, ttl time.Duration) error
	// ConsumeOAuthState 原子读取并删除 OAuth state，防止回调链接被二次兑换。
	ConsumeOAuthState(ctx context.Context, state string) (string, error)
	// SavePendingGitHubSignup 暂存待补充邀请码的 GitHub 首次建号授权快照，并清理历史失败计数。
	SavePendingGitHubSignup(ctx context.Context, token, payload string, ttl time.Duration) error
	// GetPendingGitHubSignup 只读读取待补充邀请码的 GitHub 授权快照；不存在或已过期时返回 ErrInvalidState。
	GetPendingGitHubSignup(ctx context.Context, token string) (string, error)
	// DeletePendingGitHubSignup 删除待补充邀请码的 GitHub 授权快照及失败计数。
	DeletePendingGitHubSignup(ctx context.Context, token string) error
	// RecordPendingGitHubSignupFailure 原子记录一次邀请码错误；达到 maxAttempts 上限时自动作废该凭证并返回 invalidated=true。
	RecordPendingGitHubSignupFailure(ctx context.Context, token string, maxAttempts int, ttl time.Duration) (invalidated bool, err error)
}

type redisSessionStore struct {
	client *redis.Client
}

// NewRedisSessionStore 构造基于 Redis 的会话与临时凭证存储。
func NewRedisSessionStore(client *redis.Client) SessionStore {
	return &redisSessionStore{client: client}
}

func randomHexToken(byteLen int) (string, error) {
	buf := make([]byte, byteLen)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("生成随机令牌失败: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

func sessionKey(token string) string {
	return "tc:sess:" + token
}

func userSessionsKey(userID uint64) string {
	return fmt.Sprintf("tc:user_sess:%d", userID)
}

func emailCodeKey(email string) string {
	return "tc:email_code:" + strings.ToLower(strings.TrimSpace(email))
}

func emailFailKey(email string) string {
	return "tc:email_fail:" + strings.ToLower(strings.TrimSpace(email))
}

func oauthStateKey(state string) string {
	return "tc:gh_state:" + state
}

func pendingGitHubSignupKey(token string) string {
	return "tc:gh_signup:" + strings.TrimSpace(token)
}

func pendingGitHubSignupFailKey(token string) string {
	return "tc:gh_signup_fail:" + strings.TrimSpace(token)
}

func (s *redisSessionStore) CreateSession(ctx context.Context, userID uint64, ttl time.Duration) (string, error) {
	token, err := randomHexToken(32)
	if err != nil {
		return "", err
	}
	uidText := strconv.FormatUint(userID, 10)
	pipe := s.client.TxPipeline()
	pipe.Set(ctx, sessionKey(token), uidText, ttl)
	pipe.SAdd(ctx, userSessionsKey(userID), token)
	pipe.Expire(ctx, userSessionsKey(userID), ttl)
	if _, err := pipe.Exec(ctx); err != nil {
		return "", fmt.Errorf("写入会话失败: %w", err)
	}
	return token, nil
}

func (s *redisSessionStore) GetSessionUserID(ctx context.Context, token string) (uint64, error) {
	trimmed := strings.TrimSpace(token)
	if trimmed == "" {
		return 0, ErrInvalidState
	}
	raw, err := s.client.Get(ctx, sessionKey(trimmed)).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return 0, ErrInvalidState
		}
		return 0, err
	}
	uid, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return 0, ErrInvalidState
	}
	return uid, nil
}

func (s *redisSessionStore) DeleteSession(ctx context.Context, token string) error {
	trimmed := strings.TrimSpace(token)
	if trimmed == "" {
		return nil
	}
	uid, err := s.GetSessionUserID(ctx, trimmed)
	pipe := s.client.TxPipeline()
	pipe.Del(ctx, sessionKey(trimmed))
	if err == nil && uid > 0 {
		pipe.SRem(ctx, userSessionsKey(uid), trimmed)
	}
	_, execErr := pipe.Exec(ctx)
	return execErr
}

func (s *redisSessionStore) DeleteUserSessions(ctx context.Context, userID uint64, exceptToken string) error {
	tokens, err := s.client.SMembers(ctx, userSessionsKey(userID)).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return err
	}
	if len(tokens) == 0 {
		return nil
	}
	pipe := s.client.TxPipeline()
	for _, tok := range tokens {
		if exceptToken != "" && tok == exceptToken {
			continue
		}
		pipe.Del(ctx, sessionKey(tok))
		pipe.SRem(ctx, userSessionsKey(userID), tok)
	}
	_, execErr := pipe.Exec(ctx)
	return execErr
}

var verifyEmailCodeScript = redis.NewScript(`
local stored = redis.call("GET", KEYS[1])
if not stored then
  return 0
end
if stored == ARGV[1] then
  redis.call("DEL", KEYS[1], KEYS[2])
  return 1
end
local fails = redis.call("INCR", KEYS[2])
redis.call("EXPIRE", KEYS[2], tonumber(ARGV[2]))
if fails >= tonumber(ARGV[3]) then
  redis.call("DEL", KEYS[1], KEYS[2])
end
return 0
`)

func (s *redisSessionStore) SaveEmailCode(ctx context.Context, email, code string, ttl time.Duration) error {
	pipe := s.client.TxPipeline()
	pipe.Set(ctx, emailCodeKey(email), code, ttl)
	pipe.Del(ctx, emailFailKey(email))
	_, err := pipe.Exec(ctx)
	return err
}

func (s *redisSessionStore) VerifyAndConsumeEmailCode(ctx context.Context, email, code string) (bool, error) {
	// 通过 Lua 脚本在 Redis 内原子校验并消费验证码，连续输错 5 次后自动作废防穷举
	res, err := verifyEmailCodeScript.Run(
		ctx,
		s.client,
		[]string{emailCodeKey(email), emailFailKey(email)},
		strings.TrimSpace(code),
		600,
		5,
	).Int()
	if err != nil {
		return false, err
	}
	return res == 1, nil
}

func (s *redisSessionStore) SaveOAuthState(ctx context.Context, state, redirectPath string, ttl time.Duration) error {
	return s.client.Set(ctx, oauthStateKey(state), redirectPath, ttl).Err()
}

func (s *redisSessionStore) ConsumeOAuthState(ctx context.Context, state string) (string, error) {
	trimmed := strings.TrimSpace(state)
	if trimmed == "" {
		return "", ErrInvalidState
	}
	redirectPath, err := s.client.GetDel(ctx, oauthStateKey(trimmed)).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return "", ErrInvalidState
		}
		return "", err
	}
	return redirectPath, nil
}

var recordPendingSignupFailScript = redis.NewScript(`
local fails = redis.call("INCR", KEYS[2])
redis.call("EXPIRE", KEYS[2], tonumber(ARGV[1]))
if fails >= tonumber(ARGV[2]) then
  redis.call("DEL", KEYS[1], KEYS[2])
  return 1
end
return 0
`)

func (s *redisSessionStore) SavePendingGitHubSignup(ctx context.Context, token, payload string, ttl time.Duration) error {
	trimmed := strings.TrimSpace(token)
	if trimmed == "" {
		return ErrInvalidState
	}
	pipe := s.client.TxPipeline()
	pipe.Set(ctx, pendingGitHubSignupKey(trimmed), payload, ttl)
	pipe.Del(ctx, pendingGitHubSignupFailKey(trimmed))
	_, err := pipe.Exec(ctx)
	return err
}

func (s *redisSessionStore) GetPendingGitHubSignup(ctx context.Context, token string) (string, error) {
	trimmed := strings.TrimSpace(token)
	if trimmed == "" {
		return "", ErrInvalidState
	}
	raw, err := s.client.Get(ctx, pendingGitHubSignupKey(trimmed)).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return "", ErrInvalidState
		}
		return "", err
	}
	return raw, nil
}

func (s *redisSessionStore) DeletePendingGitHubSignup(ctx context.Context, token string) error {
	trimmed := strings.TrimSpace(token)
	if trimmed == "" {
		return nil
	}
	return s.client.Del(ctx, pendingGitHubSignupKey(trimmed), pendingGitHubSignupFailKey(trimmed)).Err()
}

func (s *redisSessionStore) RecordPendingGitHubSignupFailure(ctx context.Context, token string, maxAttempts int, ttl time.Duration) (bool, error) {
	trimmed := strings.TrimSpace(token)
	if trimmed == "" {
		return true, ErrInvalidState
	}
	if maxAttempts <= 0 {
		maxAttempts = 5
	}
	ttlSeconds := int64(ttl / time.Second)
	if ttlSeconds <= 0 {
		ttlSeconds = 600
	}
	res, err := recordPendingSignupFailScript.Run(
		ctx,
		s.client,
		[]string{pendingGitHubSignupKey(trimmed), pendingGitHubSignupFailKey(trimmed)},
		ttlSeconds,
		maxAttempts,
	).Int()
	if err != nil {
		return false, err
	}
	return res == 1, nil
}
