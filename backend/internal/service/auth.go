package service

import (
	"context"
	"errors"
	"time"

	"github.com/cyi-cc/fun"
	"github.com/golang-jwt/jwt/v5"
	"github.com/valyala/fasthttp"
	"golang.org/x/crypto/bcrypt"

	"github.com/cyi-cc/proxy2api/backend/internal/config"
	"github.com/cyi-cc/proxy2api/backend/internal/dto"
	"github.com/cyi-cc/proxy2api/backend/internal/platform"
	"github.com/cyi-cc/proxy2api/backend/internal/store"
)

// 会话策略（JWT 无状态）：签发 24h；token 签发满 2h 仍在有效期内时，
// 守卫自动续签并通过响应头 X-Renewed-Token 下发新 token——
// 前端无感替换，活跃不掉线，闲置 24h 强制重登。
const (
	sessionTTL         = 24 * time.Hour
	sessionRenewAfter  = 2 * time.Hour
	headerRenewedToken = "X-Renewed-Token"
)

const authErrCode = 4001

// claims 与库无关的 JWT 载荷。
type claims struct {
	UID  int64  `json:"uid"`
	Name string `json:"name"`
	Role string `json:"role"`
	jwt.RegisteredClaims
}

func signToken(secret string, uid int64, name, role string) (string, time.Time, error) {
	now := time.Now()
	exp := now.Add(sessionTTL)
	t := jwt.NewWithClaims(jwt.SigningMethodHS256, claims{
		UID: uid, Name: name, Role: role,
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(exp),
		},
	})
	s, err := t.SignedString([]byte(secret))
	return s, exp, err
}

func parseToken(secret, raw string) (*claims, error) {
	c := &claims{}
	_, err := jwt.ParseWithClaims(raw, c, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, errors.New("unexpected signing method")
		}
		return []byte(secret), nil
	})
	if err != nil {
		return nil, err
	}
	return c, nil
}

// requestSession 守卫校验后挂到 RequestCtx 的当前用户。
type requestSession struct {
	userID   int64
	username string
	role     string
	token    string
}

type sessionKey struct{}

var sessionUserKey sessionKey

func setRequestSession(ctx *fasthttp.RequestCtx, s requestSession) {
	ctx.SetUserValue(sessionUserKey, s)
}

// SessionFrom 取当前登录用户；守卫已保证存在。
func SessionFrom(ctx *fasthttp.RequestCtx) (requestSession, error) {
	if ctx == nil {
		return requestSession{}, errors.New("auth session: missing request context")
	}
	s, ok := ctx.UserValue(sessionUserKey).(requestSession)
	if !ok || s.userID == 0 {
		return requestSession{}, errors.New("auth session: validated session missing")
	}
	return s, nil
}

// ---- AuthSvc ----

type AuthSvc struct {
	fun.Ctx
	DB  *platform.DB
	Cfg *config.Config `fun:"auto"`
}

// Login 单管理员制：只验密码，命中唯一 admin 账号签发 JWT（24h）。
func (s *AuthSvc) Login(d dto.LoginDto) (dto.SessionView, error) {
	user, err := s.DB.Q.GetAdminUser(context.Background())
	if err != nil {
		return dto.SessionView{}, fun.Error(5001, "管理员账号未初始化")
	}
	if user.Status != "active" {
		return dto.SessionView{}, fun.Error(4001, "账号已停用")
	}
	if bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(d.Password)) != nil {
		return dto.SessionView{}, fun.Error(4001, "密码错误")
	}
	token, exp, err := signToken(s.Cfg.JWTSecret, user.ID, user.Username, user.Role)
	if err != nil {
		return dto.SessionView{}, err
	}
	return dto.SessionView{
		Token:     token,
		Username:  user.Username,
		Role:      user.Role,
		ExpiresAt: exp.UTC().Format("2006-01-02 15:04:05"),
	}, nil
}

// Logout 无状态 JWT：服务端无会话可销，前端清本地 token 即登出。
func (s *AuthSvc) Logout() error {
	return nil
}

// Me 当前登录用户。
func (s *AuthSvc) Me() (dto.SessionView, error) {
	sess, err := SessionFrom(s.RequestCtx)
	if err != nil {
		return dto.SessionView{}, fun.Error(authErrCode, "请先登录")
	}
	return dto.SessionView{Username: sess.username, Role: sess.role}, nil
}

// ChangePassword 修改管理密码：校验旧密码后重哈希入库。
// 已签发 JWT 继续有效（无状态会话），下次登录起用新密码。
func (s *AuthSvc) ChangePassword(d dto.ChangePasswordDto) error {
	user, err := s.DB.Q.GetAdminUser(context.Background())
	if err != nil {
		return fun.Error(5001, "管理员账号未初始化")
	}
	if bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(d.Old)) != nil {
		return fun.Error(4001, "旧密码错误")
	}
	if len(d.New) < 8 {
		return fun.Error(4001, "新密码至少 8 位")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(d.New), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	return s.DB.Q.UpdateUserPassword(context.Background(), store.UpdateUserPasswordParams{
		PasswordHash: string(hash), ID: user.ID,
	})
}

// ---- AuthGuard ----

type authPolicy uint8

const (
	policyDeny authPolicy = iota
	policyPublic
	policyAuthenticated
)

// endpointPolicies 未登记的端点一律拒绝——新服务方法必须显式登记。
var endpointPolicies = map[string]authPolicy{
	"AuthSvc.Login":          policyPublic,
	"AuthSvc.Logout":         policyAuthenticated,
	"AuthSvc.Me":             policyAuthenticated,
	"AuthSvc.ChangePassword": policyAuthenticated,

	"DashboardSvc.Stats": policyAuthenticated,

	"AccountSvc.AdminList":   policyAuthenticated,
	"AccountSvc.Add":         policyAuthenticated,
	"AccountSvc.Update":      policyAuthenticated,
	"AccountSvc.Toggle":      policyAuthenticated,
	"AccountSvc.Delete":      policyAuthenticated,
	"AccountSvc.DeleteBatch": policyAuthenticated,

	"OutlookSvc.Import":     policyAuthenticated,
	"OutlookSvc.List":       policyAuthenticated,
	"OutlookSvc.Delete":     policyAuthenticated,
	"OutlookSvc.DeleteMany": policyAuthenticated,
	"OutlookSvc.Verify":     policyAuthenticated,
	"OutlookSvc.VerifyMany": policyAuthenticated,
	"OutlookSvc.Mails":      policyAuthenticated,
	"OutlookSvc.Body":       policyAuthenticated,
	"OutlookSvc.Reset":      policyAuthenticated,

	"RegSvc.Status":     policyAuthenticated,
	"RegSvc.Start":      policyAuthenticated,
	"RegSvc.Stop":       policyAuthenticated,
	"RegSvc.SetWorkers": policyAuthenticated,

	"ModelSvc.List":   policyAuthenticated,
	"ModelSvc.Save":   policyAuthenticated,
	"ModelSvc.Delete": policyAuthenticated,
	"ModelSvc.Test":   policyAuthenticated,

	"TokenSvc.List":       policyAuthenticated,
	"TokenSvc.Create":     policyAuthenticated,
	"TokenSvc.Toggle":     policyAuthenticated,
	"TokenSvc.Delete":     policyAuthenticated,
	"TokenSvc.Default":    policyAuthenticated,
	"TokenSvc.Regenerate": policyAuthenticated,

	"LogSvc.List":         policyAuthenticated,
	"UserSvc.List":        policyAuthenticated,
	"SystemSvc.Info":      policyAuthenticated,
	"SystemSvc.GetProxy":  policyAuthenticated,
	"SystemSvc.SaveProxy": policyAuthenticated,
	"SystemSvc.TestProxy": policyAuthenticated,

	// 授权端点自身豁免授权闸门(激活/查状态在未授权时也必须可用)
	"LicenseSvc.Status":   policyAuthenticated,
	"LicenseSvc.Activate": policyAuthenticated,
}

// AuthGuard 管理后台唯一鉴权边界：state.token → JWT 校验 + 滑动续签。
type AuthGuard struct {
	Cfg *config.Config `fun:"auto"`
}

func (g *AuthGuard) Guard(ctx fun.Ctx) error {
	policy := endpointPolicies[ctx.ServiceName+"."+ctx.MethodName]
	if policy == policyDeny {
		return fun.Error(4003, "接口未登记鉴权策略")
	}
	if policy == policyPublic {
		return nil
	}
	// 授权闸门:未激活/失效时整站管理接口拒用(LicenseSvc 自身除外,
	// 否则前端拿不到状态无法弹激活界面);先返回授权错误而不是踢回登录页。
	if ctx.ServiceName != "LicenseSvc" && !Licensed() {
		return fun.Error(licenseErrCode, "授权无效,请先激活卡密")
	}
	if ctx.RequestCtx == nil {
		return errors.New("auth guard: missing request context")
	}
	raw := ctx.State["token"]
	if raw == "" {
		return fun.Error(authErrCode, "请先登录")
	}
	c, err := parseToken(g.Cfg.JWTSecret, raw)
	if err != nil {
		return fun.Error(authErrCode, "登录已过期，请重新登录")
	}
	// 滑动续签：签发满 2h 仍在有效期内 → 换发新 token，经响应头下发
	if c.IssuedAt != nil && time.Since(c.IssuedAt.Time) > sessionRenewAfter {
		if renewed, _, err := signToken(g.Cfg.JWTSecret, c.UID, c.Name, c.Role); err == nil {
			ctx.RequestCtx.Response.Header.Set(headerRenewedToken, renewed)
		}
	}
	setRequestSession(ctx.RequestCtx, requestSession{
		userID: c.UID, username: c.Name, role: c.Role, token: raw,
	})
	return nil
}
