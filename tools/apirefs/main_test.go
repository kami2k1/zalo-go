package main

import (
	"go/token"
	"slices"
	"testing"
)

func TestReferencesSeparateWrappersAndTerminateCycles(t *testing.T) {
	direct, edges := graph{}, graph{}
	direct.add("Group.Invite", "panel.go:12")
	direct.add("Group.Invite", "group.go:5")
	edges.add("Group.Invite", "Group.InviteWithResult")
	edges.add("Group.InviteWithResult", "Group.Invite")
	edges.add("Group.InviteWithResult", "Group.request")
	edges.add("Group.unused", "Group.request")
	r := index(direct, edges)
	if !slices.Equal(r["Group.Invite"].Direct, []string{"group.go:5", "panel.go:12"}) || len(r["Group.Invite"].Via) != 0 ||
		!slices.Equal(r["Group.request"].Via, []string{"Group.Invite"}) || len(r["Group.InviteWithResult"].Direct) != 0 {
		t.Fatalf("wrong graph: %v", r)
	}
}

func TestDesktopSourcePath(t *testing.T) {
	if got := desktopRef(token.Position{Filename: "/app/internal/desktop/calls.go", Line: 7}); got != "internal/desktop/calls.go:7" {
		t.Fatal(got)
	}
	if !isCore(core) || !isCore(implementation) || isCore(core+"/event") {
		t.Fatal("wrong API packages")
	}
}
