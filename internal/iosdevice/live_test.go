package iosdevice

import (
	"context"
	"os"
	"testing"
	"time"
)

// A real device and this Mac's keychain: HMK_IOS_LIVE=1.
func TestLive(t *testing.T) {
	if os.Getenv("HMK_IOS_LIVE") == "" {
		t.Skip("HMK_IOS_LIVE not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	devs, err := List(ctx)
	t.Logf("devices %+v %v", devs, err)
	teams, err := Teams(ctx)
	t.Logf("teams %+v %v", teams, err)
	if len(devs) > 0 {
		d, addr, err := Details(ctx, devs[0].UDID)
		t.Logf("details %+v %s %v", d, addr, err)
	}
	h := Helper{Dir: os.Getenv("HMK_IOS_PRODUCTS")}
	if h.Dir != "" {
		p, err := h.Profile()
		t.Logf("profile %+v %v", p, err)
	}
}
