package main

import (
	"reflect"
	"testing"
	"time"
)

func TestParseExecRunReview(t *testing.T) {
	args, flags, err := parseExecArgs([]string{
		"run-review", "unit", "001", "security", "--attempt", "a1",
		"--executor", "custom", "--vendor", "other", "--model", "test",
		"--locality", "remote", "--execution-ref", "review-1", "--timeout", "2s",
		"--", "tool", "--vendor", "argument-for-command", "--timeout", "invalid",
	})
	want := []string{"run-review", "unit", "001", "security", "--", "tool", "--vendor", "argument-for-command", "--timeout", "invalid"}
	if err != nil || !reflect.DeepEqual(args, want) || flags.Timeout != 2*time.Second || flags.Attempt != "a1" || flags.Vendor != "other" || flags.ExecutionRef != "review-1" {
		t.Fatalf("args=%v flags=%#v err=%v", args, flags, err)
	}
	for _, duration := range []string{"0s", "-1s", "invalid"} {
		if _, _, err := parseExecArgs([]string{"run-review", "--timeout", duration}); err == nil {
			t.Fatalf("accepted timeout %q", duration)
		}
	}
	if _, _, err := parseExecArgs([]string{"run-review", "--timeout"}); err == nil {
		t.Fatal("accepted missing timeout")
	}
}
