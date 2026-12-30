package store

import (
	"testing"
	"time"
)

// TestOnSettingChange 验证设置变更回调在 SetSetting 后触发。
func TestOnSettingChange(t *testing.T) {
	db, err := OpenTest()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	got := make(chan string, 1)
	db.OnSettingChange(func(key, value string) {
		if key == "theme" {
			got <- value
		}
	})

	if err := db.SetSetting("theme", "浅色"); err != nil {
		t.Fatal(err)
	}

	select {
	case v := <-got:
		if v != "浅色" {
			t.Fatalf("回调值 = %q, 期望 浅色", v)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("设置变更回调未触发")
	}
}
