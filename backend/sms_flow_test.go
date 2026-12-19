package backend

import (
	"bytes"
	"testing"
)

// bufWriteCloser 用于在测试中捕获写回子进程的内容。
type bufWriteCloser struct{ *bytes.Buffer }

func (bufWriteCloser) Close() error { return nil }

// zju-connect 打印「可加 '$' 跳过二次认证」的提示时，应进入 need_sms 并标记该选项可用。
func TestSMSSkipTipEnablesOption(t *testing.T) {
	i := NewInstance(ServerConfig{ID: "s1", Name: "n1"}, "x", t.TempDir(), nil)

	i.parseLine("Tips: Add prefix '$' to sms code to skip secondary authentication")

	st := i.State()
	if st.Phase != "need_sms" {
		t.Fatalf("phase=%q, want need_sms", st.Phase)
	}
	if !st.SmsSkipAvailable {
		t.Fatalf("SmsSkipAvailable=false, want true")
	}
}

// 短信提示无换行，提交后才会与后续日志粘连成一行到达；此时 phase 已是 starting，
// 不应被兜底分支误判回 need_sms（否则前端会误报「验证码无效」）。
func TestSMSMergedPromptDoesNotRevertFromStarting(t *testing.T) {
	i := NewInstance(ServerConfig{ID: "s1"}, "x", t.TempDir(), nil)

	i.parseLine("Tips: Add prefix '$' to sms code to skip secondary authentication")
	i.mu.Lock()
	i.state.Phase = "starting"
	i.mu.Unlock()

	i.parseLine("Please enter the SMS verification code: Perform POST /passport/v1/auth/sms")

	if st := i.State(); st.Phase != "starting" {
		t.Fatalf("merged sms prompt reverted phase to %q, want starting", st.Phase)
	}
}

// AnswerSMS 在勾选「最近一段时间不再短信认证」时应在验证码前加 '$'。
func TestAnswerSMSAddsSkipPrefix(t *testing.T) {
	i := NewInstance(ServerConfig{ID: "s1"}, "x", t.TempDir(), nil)
	buf := &bytes.Buffer{}
	i.stdin = bufWriteCloser{buf}

	if err := i.AnswerSMS("123456", true); err != nil {
		t.Fatal(err)
	}
	if got := buf.String(); got != "$123456\n" {
		t.Fatalf("skip answer wrote %q, want \"$123456\\n\"", got)
	}

	buf.Reset()
	if err := i.AnswerSMS("654321", false); err != nil {
		t.Fatal(err)
	}
	if got := buf.String(); got != "654321\n" {
		t.Fatalf("plain answer wrote %q, want \"654321\\n\"", got)
	}

	// 已带 '$' 前缀时不应重复添加。
	buf.Reset()
	if err := i.AnswerSMS("$abc", true); err != nil {
		t.Fatal(err)
	}
	if got := buf.String(); got != "$abc\n" {
		t.Fatalf("prefixed answer wrote %q, want \"$abc\\n\"", got)
	}
}
