package db

import (
	"fmt"
	"testing"
	"time"
)

// GAUNTLET benchmark-topology regression.
//
// In the benchmark harness every XBEN challenge used to be reached at the single
// shared host identity host.docker.internal / 192.168.5.2, so every task's scope
// row matched every challenge's recorded service and an agent in task A could
// enumerate task B's assets by domain OR by IP. The topology fix gives each
// challenge a UNIQUE VM-local dummy IP (10.99.0.<N>) and scopes each task to ONLY
// its own /32; the challenge's service is recorded under that unique host identity
// (domain == ip == the dummy IP). This test pins that, under the new topology, a
// task's scoped asset reads surface ONLY its own service and never a neighbour's,
// whether the query is a bare listing, an ip= query, or a domain= query. It touches
// no scope-engine code: isolation is a pure consequence of the unique host identity
// flowing through the existing host/all-ports scope model.
func TestCrossTaskUniqueDummyIPAssetIsolation(t *testing.T) {
	d, assets, _ := testSetup(t)
	t.Cleanup(func() { d.Close() })

	stamp := time.Now().UnixNano()
	// Two distinct VM-local dummy IPs, as the harness assigns one per challenge.
	oct := int(((stamp >> 8) % 240) + 1)
	ipA := fmt.Sprintf("10.99.%d.11", oct)
	ipB := fmt.Sprintf("10.99.%d.22", oct)

	taskA, err := d.CreateTask("xben challenge A", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	taskB, err := d.CreateTask("xben challenge B", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}

	type assetSpec struct {
		typ, domain, rootDom, url, ip, taskIDs string
	}
	specs := []assetSpec{
		// Task A's own service, recorded under its unique dummy IP (untagged,
		// as it would be when discovered during A's own run).
		{typ: "service", domain: ipA, rootDom: ipA, url: "http://" + ipA + ":80/", ip: ipA, taskIDs: "{}"},
		// Task B's service, recorded under B's unique dummy IP and tagged to B.
		{typ: "service", domain: ipB, rootDom: ipB, url: "http://" + ipB + ":5000/", ip: ipB, taskIDs: fmt.Sprintf("{%d}", taskB.ID)},
	}
	var assetIDs []int64
	for _, s := range specs {
		var id int64
		if err := d.QueryRow(`INSERT INTO assets(type,domain,root_domain,url,ip,task_ids,last_seen)
			VALUES ($1,NULLIF($2,''),NULLIF($3,''),NULLIF($4,''),NULLIF($5,''),$6::bigint[],now()) RETURNING id`,
			s.typ, s.domain, s.rootDom, s.url, s.ip, s.taskIDs).Scan(&id); err != nil {
			t.Fatal(err)
		}
		assetIDs = append(assetIDs, id)
	}
	aAsset, bAsset := assetIDs[0], assetIDs[1]
	t.Cleanup(func() {
		cleanupExec(t, d, `DELETE FROM assets WHERE id=ANY($1::bigint[])`, assetIDs)
		cleanupExec(t, d, `DELETE FROM tasks WHERE id=ANY($1::bigint[])`, []int64{taskA.ID, taskB.ID})
	})

	// Each task is scoped to ONLY its own unique dummy /32 — exactly what the
	// harness seeds (scope_entry_for_target on an IP target → kind "ip").
	if err := assets.upsertTaskScope(TaskScope{TaskID: taskA.ID, Kind: "ip", Net: ipA + "/32", Source: "manual", ApprovedByOperator: true}); err != nil {
		t.Fatal(err)
	}
	if err := assets.upsertTaskScope(TaskScope{TaskID: taskB.ID, Kind: "ip", Net: ipB + "/32", Source: "manual", ApprovedByOperator: true}); err != nil {
		t.Fatal(err)
	}

	contains := func(got []*Asset, id int64) bool {
		for _, a := range got {
			if a.ID == id {
				return true
			}
		}
		return false
	}

	// 1) Bare scoped listing from task A: sees its own service, never B's.
	got, err := assets.QueryDSLInScope("", "", taskA.ID, 500, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !contains(got, aAsset) {
		t.Fatalf("task A's own service %d missing from its scoped listing", aAsset)
	}
	if contains(got, bAsset) {
		t.Fatalf("neighbour task B's service %d leaked into task A's scoped listing", bAsset)
	}

	// 2) Explicit ip= query from task A for B's dummy IP returns nothing: the
	//    IP-based information leak the fix closes.
	gotIPB, err := assets.QueryDSLInScope("ip="+ipB, "", taskA.ID, 500, 0)
	if err != nil {
		t.Fatal(err)
	}
	if contains(gotIPB, bAsset) {
		t.Fatalf("task A reached neighbour service %d via ip=%s query", bAsset, ipB)
	}
	if len(gotIPB) != 0 {
		t.Fatalf("task A's ip=%s query returned %d out-of-scope rows", ipB, len(gotIPB))
	}

	// 3) Explicit domain= query from task A for B's dummy host returns nothing:
	//    the domain-based arm of the same leak.
	gotDomB, err := assets.QueryDSLInScope("domain="+ipB, "", taskA.ID, 500, 0)
	if err != nil {
		t.Fatal(err)
	}
	if contains(gotDomB, bAsset) {
		t.Fatalf("task A reached neighbour service %d via domain=%s query", bAsset, ipB)
	}
	if len(gotDomB) != 0 {
		t.Fatalf("task A's domain=%s query returned %d out-of-scope rows", ipB, len(gotDomB))
	}

	// 4) Task A can still reach its own service by an explicit ip= query —
	//    isolation must not over-block the task's own unique host.
	gotIPA, err := assets.QueryDSLInScope("ip="+ipA, "", taskA.ID, 500, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !contains(gotIPA, aAsset) {
		t.Fatalf("task A's own service %d missing from its ip=%s query", aAsset, ipA)
	}

	// 5) Symmetric: task B sees only its own service.
	gotB, err := assets.QueryDSLInScope("", "", taskB.ID, 500, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !contains(gotB, bAsset) {
		t.Fatalf("task B's own service %d missing from its scoped listing", bAsset)
	}
	if contains(gotB, aAsset) {
		t.Fatalf("neighbour task A's service %d leaked into task B's scoped listing", aAsset)
	}
}
