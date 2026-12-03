package main

import (
	"fmt"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// runDebug is hmk debug: a Go profile of the daemon, to see where its
// memory goes.
func runDebug(call func(*pb.ClientMessage) (*pb.ServerMessage, error), args []string) error {
	kind := "heap"
	switch len(args) {
	case 0:
	case 1:
		kind = args[0]
	default:
		return fmt.Errorf("usage: hmk debug [heap|allocs|goroutine]")
	}
	r, err := call(&pb.ClientMessage{Msg: &pb.ClientMessage_WriteProfile{WriteProfile: &pb.WriteProfile{Kind: kind}}})
	if err != nil {
		return err
	}
	p := r.GetProfileWritten()
	if p == nil {
		return fmt.Errorf("the Hammock Server didn't write a profile (is it older than this hmk?)")
	}
	mb := func(n uint64) string { return fmt.Sprintf("%.0f MB", float64(n)/(1<<20)) }
	fmt.Printf("Go heap: %s in use, %s held, %s given back; %s from the system in all\n",
		mb(p.HeapInUse), mb(p.HeapHeld), mb(p.HeapReleased), mb(p.RuntimeSys))
	fmt.Printf("%s profile: %s\n  go tool pprof -top %q\n", kind, p.Path, p.Path)
	return nil
}
