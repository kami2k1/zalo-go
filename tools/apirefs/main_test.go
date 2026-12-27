package main

import (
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
