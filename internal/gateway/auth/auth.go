package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"
)

const (
	RoleClient   = "CLIENT"
	RoleOperator = "OPERATOR"
	RoleAdmin    = "ADMIN"
)

var ErrInvalidCredentials = errors.New("invalid credentials")
var ErrUserInactive = errors.New("user is inactive")
var ErrTokenRevoked = errors.New("token is revoked")

type User struct {
	ID           string
	Login        string
	PasswordHash string
	Role         string
	Status       string
}

type Claims struct {
	UserID string `json:"user_id"`
	Role   string `json:"role"`
	jwt.RegisteredClaims
}

// TokenBlacklist хранит отозванные токены до истечения их срока действия.
// Реализация на Redis подключается в main; в тестах используется заглушка в памяти.
type TokenBlacklist interface {
	Revoke(ctx context.Context, tokenID string, ttl time.Duration) error
	IsRevoked(ctx context.Context, tokenID string) (bool, error)
}

type RedisBlacklist struct {
	client *redis.Client
	prefix string
}

func NewRedisBlacklist(addr string) *RedisBlacklist {
	return &RedisBlacklist{
		client: redis.NewClient(&redis.Options{Addr: addr}),
		prefix: "jwt:revoked:",
	}
}

func (b *RedisBlacklist) Ping(ctx context.Context) error {
	if b == nil || b.client == nil {
		return errors.New("redis blacklist is not configured")
	}
	return b.client.Ping(ctx).Err()
}

func (b *RedisBlacklist) Close() error {
	if b == nil || b.client == nil {
		return nil
	}
	return b.client.Close()
}

func (b *RedisBlacklist) Revoke(ctx context.Context, tokenID string, ttl time.Duration) error {
	if b == nil || b.client == nil {
		return errors.New("redis blacklist is not configured")
	}
	if ttl <= 0 {
		return nil
	}
	return b.client.Set(ctx, b.prefix+tokenID, "1", ttl).Err()
}

func (b *RedisBlacklist) IsRevoked(ctx context.Context, tokenID string) (bool, error) {
	if b == nil || b.client == nil {
		return false, errors.New("redis blacklist is not configured")
	}
	n, err := b.client.Exists(ctx, b.prefix+tokenID).Result()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// tokenID avoids storing a raw JWT in Redis: only its SHA-256 digest is kept.
func tokenID(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

type Service struct {
	pool      *pgxpool.Pool
	secret    []byte
	ttl       time.Duration
	issuer    string
	blacklist TokenBlacklist
}

func NewService(pool *pgxpool.Pool, secret string, ttl time.Duration) *Service {
	return NewServiceWithBlacklist(pool, secret, ttl, nil)
}

func NewServiceWithBlacklist(pool *pgxpool.Pool, secret string, ttl time.Duration, blacklist TokenBlacklist) *Service {
	if ttl <= 0 {
		ttl = time.Hour
	}
	return &Service{pool: pool, secret: []byte(secret), ttl: ttl, issuer: "grpc-bank-gateway", blacklist: blacklist}
}

func (s *Service) Authenticate(ctx context.Context, login, password string) (string, *User, error) {
	if s == nil || s.pool == nil {
		return "", nil, fmt.Errorf("auth service not configured")
	}
	const q = `SELECT id::text, login, password_hash, role, status FROM users WHERE login = $1`
	var u User
	err := s.pool.QueryRow(ctx, q, login).Scan(&u.ID, &u.Login, &u.PasswordHash, &u.Role, &u.Status)
	if err != nil {
		return "", nil, ErrInvalidCredentials
	}
	if u.Status != "ACTIVE" {
		return "", nil, ErrUserInactive
	}
	if err := bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(password)); err != nil {
		return "", nil, ErrInvalidCredentials
	}
	now := time.Now()
	claims := Claims{
		UserID: u.ID,
		Role:   u.Role,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   u.ID,
			Issuer:    s.issuer,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(s.ttl)),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString(s.secret)
	if err != nil {
		return "", nil, err
	}
	return signed, &u, nil
}

func (s *Service) ParseToken(tokenStr string) (*Claims, error) {
	return s.ParseTokenContext(context.Background(), tokenStr)
}

func (s *Service) ParseTokenContext(ctx context.Context, tokenStr string) (*Claims, error) {
	if s == nil {
		return nil, fmt.Errorf("auth service not configured")
	}
	claims, err := s.parseUnchecked(tokenStr)
	if err != nil {
		return nil, err
	}
	if s.blacklist != nil {
		revoked, err := s.blacklist.IsRevoked(ctx, tokenID(tokenStr))
		if err != nil {
			return nil, fmt.Errorf("check token revocation: %w", err)
		}
		if revoked {
			return nil, ErrTokenRevoked
		}
	}
	return claims, nil
}

func (s *Service) parseUnchecked(tokenStr string) (*Claims, error) {
	tok, err := jwt.ParseWithClaims(tokenStr, &Claims{}, func(t *jwt.Token) (interface{}, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method")
		}
		return s.secret, nil
	}, jwt.WithIssuer(s.issuer))
	if err != nil {
		return nil, err
	}
	claims, ok := tok.Claims.(*Claims)
	if !ok || !tok.Valid {
		return nil, fmt.Errorf("invalid token")
	}
	return claims, nil
}

// RevokeToken adds the token to the blacklist until its own exp claim.
func (s *Service) RevokeToken(ctx context.Context, tokenStr string) error {
	if s == nil {
		return fmt.Errorf("auth service not configured")
	}
	if s.blacklist == nil {
		return fmt.Errorf("token blacklist is not configured")
	}
	claims, err := s.parseUnchecked(tokenStr)
	if err != nil {
		return err
	}
	if claims.ExpiresAt == nil {
		return fmt.Errorf("token has no expiration")
	}
	return s.blacklist.Revoke(ctx, tokenID(tokenStr), time.Until(claims.ExpiresAt.Time))
}

type ctxKey string

const userContextKey ctxKey = "auth_user"

func WithUser(ctx context.Context, claims *Claims) context.Context {
	return context.WithValue(ctx, userContextKey, claims)
}

func UserFromContext(ctx context.Context) *Claims {
	v := ctx.Value(userContextKey)
	if v == nil {
		return nil
	}
	c, _ := v.(*Claims)
	return c
}

func HashPassword(password string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
