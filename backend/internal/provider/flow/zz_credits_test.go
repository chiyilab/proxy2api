package flow

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"
)

func TestZZCredits(t *testing.T) {
	if os.Getenv("FLOW_LIVE") != "1" {
		t.Skip()
	}
	cookie := os.Getenv("GOOGLE_COOKIE")
	if cookie == "" {
		t.Skip("no cookie")
	}
	c, err := NewProtoClient(cookie, "", "socks5://127.0.0.1:7897")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	n, err := c.Credits(ctx)
	t.Logf("credits=%d err=%v", n, err)
	fmt.Println("CREDITS", n)
}
