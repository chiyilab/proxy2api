package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/cyi-cc/fun"

	"github.com/cyi-cc/proxy2api/backend/internal/config"
	"github.com/cyi-cc/proxy2api/backend/internal/dto"
	"github.com/cyi-cc/proxy2api/backend/internal/gptreg/pkg/authflow"
	"github.com/cyi-cc/proxy2api/backend/internal/platform"
	"github.com/cyi-cc/proxy2api/backend/internal/provider/chatgpt"
	"github.com/cyi-cc/proxy2api/backend/internal/store"
)

// ─────────────────────────────────────────────────────────────────
// 注册机：从邮箱池领号 → 走 gptreg 纯协议注册 → 直接落入 provider_accounts。
// 调度状态常驻进程内存（重启即停），邮箱池状态落库。
// ─────────────────────────────────────────────────────────────────

const (
	regWorkersSetting = "reg.workers"
	regDefaultWorkers = int64(2)
	regMaxWorkers     = int64(16)
	regAttemptTimeout = 20 * time.Minute
	regMailFaultCool  = 30 * time.Minute // 收不到验证码：坏邮箱冷却
	regFailCool       = 5 * time.Minute  // 其它失败：短冷却，避免热循环
	regLogLimit       = 100
)

type regLog struct {
	at      time.Time
	level   string
	email   string
	message string
}

type regScheduler struct {
	mu     sync.Mutex
	db     *platform.DB
	cfg    *config.Config
	ready  bool
	on     bool
	stop   bool
	cancel context.CancelFunc
	// reserved：已派发未起飞的 goroutine；running：真正在注册的数量
	reserved int
	running  int
	created  int64
	failed   int64
	lastErr  string
	workers  int64
	// inflight 防重（email → true）；cool 注册失败冷却（email → 截止时间）
	inflight map[string]bool
	cool     map[string]time.Time
	fails    map[string]int
	logs     []regLog
}

var scheduler = &regScheduler{}

func (s *regScheduler) ensure(db *platform.DB, cfg *config.Config) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ready {
		return
	}
	s.db, s.cfg = db, cfg
	s.inflight = map[string]bool{}
	s.cool = map[string]time.Time{}
	s.fails = map[string]int{}
	s.workers = regWorkersFrom(cfg, db)
	s.ready = true
}

// regWorkersFrom 读取 settings.reg.workers（默认 2，上限 16）。
func regWorkersFrom(_ *config.Config, db *platform.DB) int64 {
	n := regDefaultWorkers
	if row, err := db.Q.GetSetting(context.Background(), regWorkersSetting); err == nil {
		var v int64
		if _, err := fmt.Sscanf(strings.TrimSpace(row.Value), "%d", &v); err == nil && v > 0 {
			n = v
		}
	}
	if n > regMaxWorkers {
		n = regMaxWorkers
	}
	if n < 1 {
		n = 1
	}
	return n
}

func (s *regScheduler) logf(level, email, format string, args ...any) {
	entry := regLog{at: time.Now(), level: level, email: email, message: fmt.Sprintf(format, args...)}
	s.mu.Lock()
	s.logs = append(s.logs, entry)
	if len(s.logs) > regLogLimit {
		s.logs = s.logs[len(s.logs)-regLogLimit:]
	}
	s.mu.Unlock()
	if level == "error" {
		s.mu.Lock()
		s.lastErr = entry.message
		s.mu.Unlock()
	}
}

func (s *regScheduler) snapshotLogs() []dto.RegLogView {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]dto.RegLogView, 0, len(s.logs))
	for i := len(s.logs) - 1; i >= 0; i-- { // 最新在前
		l := s.logs[i]
		out = append(out, dto.RegLogView{
			Time: l.at.Format("15:04:05"), Level: l.level, Email: l.email, Message: l.message,
		})
	}
	return out
}

// RecoverOutlookJobs 进程重启后回收上次中断遗留的 registering 行
// （内存调度状态不落库，重启即视为停止）。
func RecoverOutlookJobs(db *platform.DB) {
	ctx := context.Background()
	rows, err := db.Q.ListOutlooksByStatus(ctx, "registering")
	if err != nil {
		return
	}
	for _, o := range rows {
		_ = db.Q.SetOutlookStatus(ctx, store.SetOutlookStatusParams{
			Status: idleStatus(o), LastError: "上次注册进程中断，已恢复为可注册", ID: o.ID,
		})
	}
}

// RecoverRunningCounts 进程重启后归零 running_count 展示列：
// 强杀时在飞请求没机会跑 AccountOutcome 递减，残留会永远挂"运行中"。
func RecoverRunningCounts(db *platform.DB) {
	_ = db.Q.ResetAllRunningCounts(context.Background())
}

// RecoverRequestLogs 进程重启后把遗留的 running 请求日志标失败：
// 进程被杀时 defer 写终态没机会跑，僵尸行会永远停在"进行中"。
func RecoverRequestLogs(db *platform.DB) {
	_ = db.Q.FailRunningRequestLogs(context.Background(), "服务重启，任务中断")
}

// aliasTaken 上游判死的错误特征——出现即烧掉该次产出名额归位，
// 全部是不可恢复/无重试价值的死法：
//   already exists / invalid_auth_step   别名已注册
//   收码超时                              hotmail +tag 不投递，永远收不到
//   deleted or deactivated               账号已被上游注销
//   different authentication method      邮箱注册走别的认证方式，OTP 流不可达
//   流程完成但未获取到凭证                  授权跑完没捞到 token
//   wrong_code / too many tries          码错/尝试次数耗尽，重试同样结局
func aliasTaken(errMsg string) bool {
	l := strings.ToLower(errMsg)
	for _, sig := range []string{
		"already exists", "invalid_auth_step",
		"收码超时", "deleted or deactivated",
		"different authentication method", "未获取到凭证",
		"验证失败", "wrong_", "too many tries",
	} {
		if strings.Contains(l, sig) {
			return true
		}
	}
	return false
}

// idleStatus 邮箱非在途时的归位状态：已产出过的回 used（仍可被裂变领取），
// 未产出过的回 active。
func idleStatus(o store.Outlook) string {
	if o.RegCount > 0 {
		return "used"
	}
	return "active"
}

// regEmail 本次注册用的邮箱地址：首次用本体，之后每次裂变 local+N@domain
// （+N 邮件仍投递进本体收件箱，hotmail/icloud 均支持）。
func regEmail(o store.Outlook) string {
	if o.RegCount <= 0 {
		return o.Email
	}
	return fissionEmail(o.Email, o.RegCount)
}

// ── 对外方法 ──

type RegSvc struct {
	fun.Ctx
	DB  *platform.DB
	Cfg *config.Config `fun:"auto"`
}

func (s *RegSvc) status() dto.RegStatusView {
	v := dto.RegStatusView{Logs: scheduler.snapshotLogs()}
	scheduler.mu.Lock()
	v.On, v.Stopping = scheduler.on, scheduler.stop
	v.Running, v.Created, v.Failed = int64(scheduler.running), scheduler.created, scheduler.failed
	v.LastErr, v.Workers = scheduler.lastErr, scheduler.workers
	scheduler.mu.Unlock()
	ctx := context.Background()
	total, _ := s.DB.Q.CountOutlooks(ctx)
	active, _ := s.DB.Q.CountClaimableOutlooks(ctx)
	used, _ := s.DB.Q.CountOutlooksByStatus(ctx, "used")
	disabled, _ := s.DB.Q.CountOutlooksByStatus(ctx, "disabled")
	v.PoolTotal, v.PoolActive, v.PoolUsed, v.PoolDisable = total, active, used, disabled
	return v
}

// Status 注册任务状态（2s 轮询）。
func (s *RegSvc) Status() (dto.RegStatusView, error) {
	scheduler.ensure(s.DB, s.Cfg)
	return s.status(), nil
}

// Start 开始批量注册：邮箱池里 active 的邮箱按顺序注册，池空自动停。
func (s *RegSvc) Start() (dto.RegStatusView, error) {
	scheduler.ensure(s.DB, s.Cfg)
	if err := scheduler.start(); err != nil {
		return dto.RegStatusView{}, err
	}
	return s.status(), nil
}

// Stop 停止注册：不再派发新任务，等在途任务跑完。
func (s *RegSvc) Stop() (dto.RegStatusView, error) {
	scheduler.ensure(s.DB, s.Cfg)
	scheduler.stopLoop()
	return s.status(), nil
}

// SetWorkers 保存注册并发数并即时生效。
func (s *RegSvc) SetWorkers(d dto.RegWorkersDto) (dto.RegStatusView, error) {
	scheduler.ensure(s.DB, s.Cfg)
	n := d.Workers
	if n < 1 {
		n = 1
	}
	if n > regMaxWorkers {
		n = regMaxWorkers
	}
	if err := s.DB.Q.UpsertSetting(context.Background(), store.UpsertSettingParams{
		Key: regWorkersSetting, Value: fmt.Sprint(n),
	}); err != nil {
		return dto.RegStatusView{}, err
	}
	scheduler.mu.Lock()
	scheduler.workers = n
	scheduler.mu.Unlock()
	return s.status(), nil
}

// ── 调度循环 ──

func (s *regScheduler) start() error {
	s.mu.Lock()
	if s.on {
		s.mu.Unlock()
		return nil
	}
	s.on = true
	s.stop = false
	s.created = 0
	s.failed = 0
	s.lastErr = ""
	s.cool = map[string]time.Time{}
	s.fails = map[string]int{}
	s.inflight = map[string]bool{}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	workers := s.workers
	s.mu.Unlock()

	// 上次进程崩溃遗留的 registering 行恢复为 active。
	RecoverOutlookJobs(s.db)

	s.logf("success", "", "注册任务已启动 · 并发 %d", workers)
	go s.loop(ctx)
	return nil
}

func (s *regScheduler) stopLoop() {
	s.mu.Lock()
	if !s.on {
		s.mu.Unlock()
		return
	}
	s.stop = true
	running := s.running
	s.mu.Unlock()
	if running == 0 {
		s.finish("注册任务已停止")
		return
	}
	s.logf("info", "", "收到停止请求：等待 %d 个在途任务完成", running)
}

// finish 真正停机并释放预算。
func (s *regScheduler) finish(msg string) {
	s.mu.Lock()
	if !s.on {
		s.mu.Unlock()
		return
	}
	s.on = false
	s.stop = false
	cancel := s.cancel
	s.cancel = nil
	created, failed := s.created, s.failed
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.logf("success", "", "%s（成功 %d / 失败 %d）", msg, created, failed)
}

func (s *regScheduler) loop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		s.mu.Lock()
		on, stopping := s.on, s.stop
		running, reserved, workers := s.running, s.reserved, s.workers
		s.mu.Unlock()
		if !on {
			return
		}
		if stopping {
			if running == 0 {
				s.finish("注册任务已停止")
				return
			}
			s.sleep(ctx, time.Second)
			continue
		}
		if int64(running+reserved) >= workers {
			s.sleep(ctx, time.Second)
			continue
		}

		o, wait, ok := s.claim(ctx)
		if !ok {
			if running > 0 {
				s.sleep(ctx, time.Second)
				continue
			}
			if wait > 0 {
				// 池里还有邮箱在冷却：等到最近一个冷却结束再试。
				s.sleep(ctx, wait)
				continue
			}
			s.finish("邮箱池已无可注册邮箱")
			return
		}

		s.mu.Lock()
		s.reserved++
		s.mu.Unlock()
		go s.runOne(ctx, o)
		s.sleep(ctx, 200*time.Millisecond)
	}
}

func (s *regScheduler) sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// claim 原子领取一个可注册邮箱（active 或已产出可裂变的 used）；
// wait>0 表示有邮箱在冷却，需等待。
func (s *regScheduler) claim(ctx context.Context) (store.Outlook, time.Duration, bool) {
	rows, err := s.db.Q.ListClaimableOutlooks(ctx)
	if err != nil {
		return store.Outlook{}, 0, false
	}
	now := time.Now()
	var nextCool time.Time
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, o := range rows {
		if s.inflight[o.Email] {
			continue
		}
		if until, bad := s.cool[o.Email]; bad && now.Before(until) {
			if nextCool.IsZero() || until.Before(nextCool) {
				nextCool = until
			}
			continue
		}
		// 放到锁外执行 DB 领取会破坏候选顺序检查；这里锁内只是短 SQL，可接受。
		n, err := s.db.Q.ClaimOutlook(ctx, o.ID)
		if err != nil || n == 0 {
			continue
		}
		s.inflight[o.Email] = true
		o.Status = "registering"
		return o, 0, true
	}
	if !nextCool.IsZero() {
		wait := time.Until(nextCool)
		if wait < time.Second {
			wait = time.Second
		}
		return store.Outlook{}, wait, false
	}
	return store.Outlook{}, 0, false
}

func (s *regScheduler) runOne(ctx context.Context, o store.Outlook) {
	defer func() {
		s.mu.Lock()
		s.running--
		delete(s.inflight, o.Email)
		s.mu.Unlock()
	}()
	s.mu.Lock()
	s.reserved--
	s.running++
	s.mu.Unlock()

	rt, err := DecryptKey(s.cfg.DataSecret, o.RefreshToken)
	if err != nil {
		s.fail(o, "凭据解密失败："+err.Error(), false)
		return
	}
	proxy, _ := ResolveUpstreamProxy(ctx, s.db.Q)
	var fetcher mailboxFetcher
	if o.Kind == "mailapi" {
		fetcher = NewMailapiFetcher(rt, proxy, func(f string, a ...any) {
			s.logf("info", o.Email, f, a...)
		})
	} else {
		fetcher = NewOutlookFetcher(o.Email, o.ClientID, rt, "", func(f string, a ...any) {
			s.logf("info", o.Email, f, a...)
		})
	}

	actx, cancel := context.WithTimeout(ctx, regAttemptTimeout)
	defer cancel()

	// 先验凭据：坏凭据直接标 disabled，不浪费注册时间。
	if verr := fetcher.Verify(actx); verr != nil {
		_ = s.db.Q.SetOutlookStatus(context.Background(), store.SetOutlookStatusParams{
			Status: "disabled", LastError: truncate(verr.Error(), 200), ID: o.ID,
		})
		s.fail(o, "邮箱凭据失效："+verr.Error(), false)
		return
	}

	email := regEmail(o)
	if email != o.Email {
		s.logf("info", o.Email, "裂变注册 → %s（第 %d 次）", email, o.RegCount+1)
	}
	var res *authflow.Result
	s.logf("info", email, "开始注册 ChatGPT…")
	res, rerr := runChatGPTRegister(actx, email, proxy, fetcher, func(f string, a ...any) {
		s.logf("info", email, f, a...)
	})
	if rerr != nil {
		// 别名在上游已注册（already exists / invalid_auth_step）：
		// 裂变额度视为耗尽，直接顶到上限产满退出，不再往下一别名跳。
		// 收码超时也按产满归位：hotmail 的 +tag 别名本来就不投递，
		// 重试一万次也收不到——烧掉这次产出名额，不再空转占槽。
		if aliasTaken(rerr.Error()) || strings.Contains(rerr.Error(), "收码超时") {
			// 产满归位（reg_count+1、status=used、清错误），
			// 不走 s.fail——那不是失败，只是裂变额度耗尽。
			_ = s.db.Q.SetOutlookUsed(context.Background(), o.ID)
			s.logf("warn", o.Email, "别名 %s 已被注册，按产满归位", email)
			return
		}
		s.fail(o, rerr.Error(), true)
		return
	}
	if res == nil || res.AccessToken == "" {
		s.fail(o, "注册完成但未拿到 access_token", true)
		return
	}

	// 产出直接落号池（与手动导入同一种登录信封，后续可自动刷新 token）。
	expUnix := int64(0)
	if exp := chatgpt.JWTLifetime(res.AccessToken); !exp.IsZero() {
		expUnix = exp.Unix()
	}
	cred := encodeOpenAILogin(&openAILogin{
		Email: email, Password: res.Password, TOTP: res.TOTPSecret,
		AccessToken: res.AccessToken, ExpiresAt: expUnix,
	})
	cipher, cerr := EncryptKey(s.cfg.DataSecret, cred)
	if cerr != nil {
		s.fail(o, "凭据加密失败："+cerr.Error(), true)
		return
	}
	sum := sha256.Sum256([]byte(cred))
	hash := hex.EncodeToString(sum[:])

	// 同一注册地址重复注册（用户手动重置后重跑）时更新原账号凭据，不新增重复行。
	accounts, _ := s.db.Q.ListProviderAccounts(ctx)
	var existingID int64
	for i := range accounts {
		if accounts[i].Provider == "openai" && normalizeEmail(accounts[i].Name) == normalizeEmail(email) {
			existingID = accounts[i].ID
			break
		}
	}
	if existingID > 0 {
		_, _ = s.db.Q.SetAccountCredential(ctx, store.SetAccountCredentialParams{
			Credential: cipher, ID: existingID, Provider: "openai",
		})
		if expUnix > 0 {
			_ = s.db.Q.SetAccountTokenExpiry(ctx, existingID, expUnix, cipher)
		}
		_ = s.db.Q.SetAccountStatus(ctx, store.SetAccountStatusParams{
			Status: "importing", Note: "注册机更新凭据", ID: existingID,
		})
		go probeAccount(s.db.Q, s.cfg.DataSecret, existingID, res.AccessToken, "", "openai")
	} else {
		before, _ := s.db.Q.CountProviderAccounts(ctx)
		if err := s.db.Q.InsertProviderAccount(ctx, store.InsertProviderAccountParams{
			Provider: "openai", Name: email, Credential: cipher, CredentialHash: hash,
			Weight: 1, Concurrency: 1, Status: "importing",
		}); err != nil {
			s.fail(o, "账号落库失败："+err.Error(), true)
			return
		}
		after, _ := s.db.Q.CountProviderAccounts(ctx)
		if after > before {
			all, _ := s.db.Q.ListProviderAccounts(ctx)
			for i := range all {
				if all[i].CredentialHash == hash {
					if expUnix > 0 {
						_ = s.db.Q.SetAccountTokenExpiry(ctx, all[i].ID, expUnix, cipher)
					}
					go probeAccount(s.db.Q, s.cfg.DataSecret, all[i].ID, res.AccessToken, "", "openai")
					break
				}
			}
		}
	}

	_ = s.db.Q.SetOutlookUsed(ctx, o.ID)
	s.mu.Lock()
	s.created++
	created := s.created
	delete(s.cool, o.Email)
	delete(s.fails, o.Email)
	s.mu.Unlock()
	s.logf("success", email, "ChatGPT 注册完成（本次累计 %d）", created)
}

// fail 记录失败：邮箱侧问题长冷却，其它问题短冷却后重试。
func (s *regScheduler) fail(o store.Outlook, reason string, retryable bool) {
	s.mu.Lock()
	s.failed++
	s.fails[o.Email]++
	attempts := s.fails[o.Email]
	s.mu.Unlock()

	if !retryable {
		_ = s.db.Q.SetOutlookStatus(context.Background(), store.SetOutlookStatusParams{
			Status: "disabled", LastError: truncate(reason, 200), ID: o.ID,
		})
		s.logf("error", o.Email, "注册失败（已停用该邮箱）：%s", reason)
		return
	}
	cool := regFailCool
	if mailboxFaultErr(reason) || attempts >= 3 {
		cool = regMailFaultCool
	}
	s.mu.Lock()
	s.cool[o.Email] = time.Now().Add(cool)
	s.mu.Unlock()
	_ = s.db.Q.SetOutlookStatus(context.Background(), store.SetOutlookStatusParams{
		Status: idleStatus(o), LastError: truncate(reason, 200), ID: o.ID,
	})
	s.logf("error", o.Email, "注册失败（%s 后重试）：%s", cool, reason)
}

func mailboxFaultErr(reason string) bool {
	for _, k := range []string{"收码超时", "收链接超时", "邮件查询失败", "等待验证码超时"} {
		if strings.Contains(reason, k) {
			return true
		}
	}
	return false
}

// ── gptreg 适配 ──

type otpProvider struct {
	f mailboxFetcher
}

func (p *otpProvider) WaitForOTP(ctx context.Context, _ string, issuedAfter time.Time) (string, error) {
	// OpenAI 邮件实测延迟 5-6 分钟，给足 8 分钟等待窗口。
	return p.f.WaitForCode(ctx, "openai", 6, issuedAfter, 8*time.Minute)
}

// runChatGPTRegister 注册一个 ChatGPT 账号并返回 access_token 等凭据。
func runChatGPTRegister(ctx context.Context, email, proxy string, fetcher mailboxFetcher, logf func(string, ...any)) (*authflow.Result, error) {
	flow := authflow.New(authflow.Config{
		Proxy:      proxy,
		Timeout:    15 * time.Minute,
		Log:        logf,
		AllowLogin: true, // 邮箱已有账号（上次中断）走 OTP 登录拿回凭证
	})
	res, err := flow.RunRegister(ctx, email, &otpProvider{f: fetcher})
	if err != nil {
		return nil, fmt.Errorf("chatgpt: %w", err)
	}
	if res != nil && res.AccessToken == "" && !res.HasPartial() {
		return nil, fmt.Errorf("chatgpt: 未获取到凭证")
	}
	return res, nil
}
