package dwsavatar

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParseDeviceLoginStderr_ChineseAndEnglish(t *testing.T) {
	now := time.Date(2026, 12, 27, 1, 0, 0, 0, time.UTC)

	zh := "正在发起钉钉设备授权...\n" +
		"授权码: WXYZ-9876\n" +
		"授权码将在 600 秒后过期。\n" +
		"授权链接（已填入授权码）：\n" +
		"https://login.dingtalk.com/oauth2/device?user_code=WXYZ-9876\n" +
		"手动输入授权码的链接：\n" +
		"https://login.dingtalk.com/oauth2/device\n"
	info := ParseDeviceLoginStderr(zh, now)
	if info.UserCode != "WXYZ-9876" {
		t.Fatalf("expected userCode WXYZ-9876, got %q", info.UserCode)
	}
	if info.ExpiresIn != 600 {
		t.Fatalf("expected expiresIn 600, got %d", info.ExpiresIn)
	}
	if info.VerificationURIComplete != "https://login.dingtalk.com/oauth2/device?user_code=WXYZ-9876" {
		t.Fatalf("unexpected complete url: %q", info.VerificationURIComplete)
	}
	if info.VerificationURI != "https://login.dingtalk.com/oauth2/device" {
		t.Fatalf("unexpected manual url: %q", info.VerificationURI)
	}
	if !info.ExpiresAt.Equal(now.Add(600 * time.Second)) {
		t.Fatalf("unexpected expiresAt: %v", info.ExpiresAt)
	}

	en := "User Code: ABCD-1234\nExpires in 300 seconds\nVerification URL: https://login.dingtalk.com/device?code=ABCD-1234\n"
	infoEn := ParseDeviceLoginStderr(en, now)
	if infoEn.UserCode != "ABCD-1234" || infoEn.ExpiresIn != 300 {
		t.Fatalf("english parse mismatch: %+v", infoEn)
	}
	if infoEn.VerificationURIComplete != "https://login.dingtalk.com/device?code=ABCD-1234" {
		t.Fatalf("english url mismatch: %q", infoEn.VerificationURIComplete)
	}
}

func TestParseRawEventLine_PreservesAiSendFlag(t *testing.T) {
	// Nested stringified transport envelope without --flatten
	line := `{"event_id":"ev-100","event_type":"user_im_message_receive_o2o_all","data":"{\"messageId\":\"msg-999\",\"openConversationId\":\"cid-1\",\"senderOpenDingtalkId\":\"odid-peer\",\"senderName\":\"张三\",\"payload\":{\"body\":{\"text\":\"你好，请确认一下\",\"messageAiSendFlag\":\"DWS\"}}}"}`
	ev, err := ParseRawEventLine(line, TriggerO2OAll)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ev.EventID != "ev-100" || ev.MessageID != "msg-999" || ev.ConversationID != "cid-1" {
		t.Fatalf("unexpected ids: %+v", ev)
	}
	if ev.SenderOpenDingTalkID != "odid-peer" || ev.SenderName != "张三" {
		t.Fatalf("unexpected sender: %+v", ev)
	}
	if ev.Content != "你好，请确认一下" {
		t.Fatalf("unexpected content: %q", ev.Content)
	}
	if ev.MessageAiSendFlag != "DWS" {
		t.Fatalf("expected messageAiSendFlag=DWS, got %q", ev.MessageAiSendFlag)
	}
	if ev.TriggerSource != TriggerO2OAll {
		t.Fatalf("expected trigger o2o_all, got %q", ev.TriggerSource)
	}

	// Group @me direct payload
	atLine := `{"eventId":"ev-200","eventType":"user_im_message_receive_at","messageId":"msg-200","conversationId":"cid-group-1","sender":{"openDingtalkId":"odid-boss","name":"李四"},"text":{"content":"@我 下午开会"}}`
	ev2, err := ParseRawEventLine(atLine, TriggerO2OAll)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ev2.TriggerSource != TriggerAtMe || ev2.Content != "@我 下午开会" || ev2.MessageAiSendFlag != "" {
		t.Fatalf("unexpected at_me parse: %+v", ev2)
	}
}

func TestEvaluateSchedule_BeijingTime(t *testing.T) {
	bj := BeijingLocation()

	// Monday 10:30 Beijing time (working hours)
	monWork := time.Date(2026, 12, 28, 10, 30, 0, 0, bj)
	// Monday 20:15 Beijing time (off hours)
	monEve := time.Date(2026, 12, 28, 20, 15, 0, 0, bj)
	// Sunday 14:00 Beijing time (weekend)
	sunAfternoon := time.Date(2026, 12, 27, 14, 0, 0, 0, bj)
	// Tuesday 07:30 Beijing time (after Monday overnight shift)
	tueEarly := time.Date(2026, 12, 29, 7, 30, 0, 0, bj)

	if !EvaluateSchedule(ScheduleAlways, ScheduleConfig{}, monWork) {
		t.Fatal("always should match monWork")
	}
	if EvaluateSchedule(ScheduleOffHours, ScheduleConfig{}, monWork) {
		t.Fatal("off_hours must NOT match Monday 10:30")
	}
	if !EvaluateSchedule(ScheduleOffHours, ScheduleConfig{}, monEve) {
		t.Fatal("off_hours must match Monday 20:15")
	}
	if !EvaluateSchedule(ScheduleOffHours, ScheduleConfig{}, sunAfternoon) {
		t.Fatal("off_hours must match Sunday 14:00")
	}

	// Custom overnight: Mon (1) 22:00 - 08:00
	overnight := ScheduleConfig{Weekdays: []int{1}, StartTime: "22:00", EndTime: "08:00"}
	monLate := time.Date(2026, 12, 28, 23, 0, 0, 0, bj)
	if !EvaluateSchedule(ScheduleCustom, overnight, monLate) {
		t.Fatal("overnight should match Mon 23:00")
	}
	if !EvaluateSchedule(ScheduleCustom, overnight, tueEarly) {
		t.Fatal("overnight should match Tue 07:30 (spillover from Mon)")
	}
	if EvaluateSchedule(ScheduleCustom, overnight, monWork) {
		t.Fatal("overnight must NOT match Mon 10:30")
	}
}

func TestUserDirsIsolationAndCredentialPackRestore(t *testing.T) {
	base := t.TempDir()
	d1, err := EnsureUserDirs(base, "user-alice")
	if err != nil {
		t.Fatal(err)
	}
	d2, err := EnsureUserDirs(base, "user-bob")
	if err != nil {
		t.Fatal(err)
	}
	if d1.RootDir == d2.RootDir || d1.ConfigDir == d2.ConfigDir || d1.KeychainDir == d2.KeychainDir {
		t.Fatalf("users must have distinct dirs: %+v vs %+v", d1, d2)
	}
	if err := os.WriteFile(filepath.Join(d1.ConfigDir, "config.json"), []byte(`{"profile":"corp1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d1.KeychainDir, "auth-token.enc"), []byte("secret-blob"), 0o600); err != nil {
		t.Fatal(err)
	}
	packed, err := PackCredentials(d1)
	if err != nil {
		t.Fatal(err)
	}
	if err := RemoveUserDirs(d1); err != nil {
		t.Fatal(err)
	}
	d1Again, err := EnsureUserDirs(base, "user-alice")
	if err != nil {
		t.Fatal(err)
	}
	if err := RestoreCredentials(d1Again, packed); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(d1Again.KeychainDir, "auth-token.enc"))
	if err != nil || string(got) != "secret-blob" {
		t.Fatalf("restored keychain mismatch: %q err=%v", string(got), err)
	}
}

func TestExecDWSRunner_MissingBinaryGracefulDegrade(t *testing.T) {
	r := NewExecDWSRunner("/nonexistent/path/to/dws-cli-binary")
	st := r.CheckBinary(context.Background())
	if st.Available {
		t.Fatalf("expected unavailable, got %+v", st)
	}
	if st.Message == "" {
		t.Fatal("expected clear Chinese degradation message")
	}
}
