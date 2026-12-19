package backend

import "testing"

// 复现 zju-connect「提示无换行、与下一行日志粘连」的场景，确保不会把已提交的状态误判回 need_captcha。
func TestCaptchaMergedPromptDoesNotRevert(t *testing.T) {
	i := NewInstance(ServerConfig{ID: "s1", Name: "n1"}, "x", t.TempDir(), nil)

	// 1) 新验证码图片保存 —— 进入 need_captcha，序号 1
	i.parseLine(`2026/11/14 16:50:04 Graph check code saved to C:\tmp\captcha.png`)
	st := i.State()
	if st.Phase != "need_captcha" || st.CaptchaSeq != 1 {
		t.Fatalf("after saved-to: phase=%q seq=%d, want need_captcha/1", st.Phase, st.CaptchaSeq)
	}

	// 2) 用户提交后，Answer 会把 phase 置为 starting
	i.mu.Lock()
	i.state.Phase = "starting"
	i.mu.Unlock()

	// 3) 粘连行：prompt 无换行，和后续日志拼成一行
	i.parseLine(`Please enter the graph check code JSON: Perform POST /passport/v1/psw`)
	st = i.State()
	if st.Phase != "starting" {
		t.Fatalf("merged prompt reverted phase to %q, want starting", st.Phase)
	}
	if st.CaptchaSeq != 1 {
		t.Fatalf("merged prompt bumped seq to %d, want 1", st.CaptchaSeq)
	}

	// 4) 登录成功
	i.parseLine(`2026/11/14 16:50:42 VPN client started`)
	if st = i.State(); st.Phase != "running" {
		t.Fatalf("after VPN client started: phase=%q, want running", st.Phase)
	}
}

// 真正的验证码校验失败（重试）应刷新序号并重新进入 need_captcha。
func TestCaptchaGenuineRetryBumpsSeq(t *testing.T) {
	i := NewInstance(ServerConfig{ID: "s1"}, "x", t.TempDir(), nil)

	i.parseLine(`2026/11/14 16:50:04 Graph check code saved to C:\tmp\captcha.png`) // seq 1
	i.mu.Lock()
	i.state.Phase = "starting"
	i.mu.Unlock()
	i.parseLine(`Please enter the graph check code JSON: Perform POST /passport/v1/psw`)
	i.parseLine(`2026/11/14 16:50:05 Captcha verification failed (attempt 1/5), retrying with new captcha...`)
	i.parseLine(`2026/11/14 16:50:05 Graph check code saved to C:\tmp\captcha.png`) // 新图 -> seq 2

	st := i.State()
	if st.Phase != "need_captcha" {
		t.Fatalf("phase=%q, want need_captcha after genuine retry", st.Phase)
	}
	if st.CaptchaSeq != 2 {
		t.Fatalf("seq=%d, want 2 after new captcha image", st.CaptchaSeq)
	}
}
