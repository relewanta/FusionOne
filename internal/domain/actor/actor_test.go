package actor

import (
	"context"
	"testing"
)

func TestPolicySameAcrossAdapters(t *testing.T) {
	for _, channel := range []Channel{HTTP, Telegram} {
		for _, role := range []string{"admin", "moderator", "owner", "user", "", "ADMIN"} {
			p := Principal{Kind: Staff, Channel: channel, ID: "7", Role: role}
			if (p.Authorize(Support, "") == nil) != (role == "admin" || role == "moderator") {
				t.Fatal(channel, role)
			}
			if (p.Authorize(Owner, "") == nil) != (role == "admin") {
				t.Fatal(channel, role)
			}
		}
	}
	for _, p := range []Principal{{}, {Kind: User, Channel: HTTP, ID: "7", Role: "admin"}, {Kind: Worker, Channel: Job, ID: "job", Role: "admin"}, {Kind: Staff, Channel: Job, ID: "7", Role: "admin"}} {
		if p.Authorize(Support, "") == nil {
			t.Fatal("privilege confusion", p)
		}
	}
	for _, channel := range []Channel{HTTP, Telegram} {
		p := Principal{Kind: User, Channel: channel, ID: "account"}
		if p.Authorize(Self, "account") != nil || p.Authorize(Self, "other") == nil || p.Authorize(FulfillPayment, "account") == nil {
			t.Fatal("ownership bypass")
		}
	}
	w := Principal{Kind: Worker, Channel: Job, ID: "job", AccountID: "account"}
	if w.Authorize(FulfillPayment, "account") != nil || w.Authorize(FulfillPayment, "other") == nil {
		t.Fatal("worker scope bypass")
	}
	w.Channel = HTTP
	if w.Authorize(FulfillPayment, "account") == nil {
		t.Fatal("client selected worker role")
	}
	if w.Authorize(Action("unknown"), "account") == nil {
		t.Fatal("unknown permission allowed")
	}
}
func TestContextCopiesAndCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	p := Principal{Kind: User, Channel: HTTP, ID: "account"}
	bound := WithContext(ctx, p)
	p.ID = "other"
	copy := FromContext(bound)
	copy.ID = "third"
	if FromContext(bound).ID != "account" {
		t.Fatal("mutable actor")
	}
	cancel()
	if bound.Err() != context.Canceled {
		t.Fatal("lost cancellation")
	}
	if FromContext(nil).ID != "" {
		t.Fatal("hidden default actor")
	}
}
