package traffic

import "testing"

func TestObserveUnrecordedStoresNothing(t *testing.T) {
	tr, err := Open(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tr.Close() })
	var primary int
	var seen []Observed
	tr.SetObserver(func(Observed) { primary++ })
	tr.AddObserver(func(o Observed) { seen = append(seen, o) })
	x := WireExchange{TaskID: "7", IntentID: 3, Method: "GET", URL: "https://app.example.com/a/1", Status: 429,
		RequestHead:  []byte("GET /a/1 HTTP/1.1\r\nHost: app.example.com\r\n\r\n"),
		ResponseHead: []byte("HTTP/1.1 429 Too Many Requests\r\nRetry-After: 60\r\n\r\n"), ResponseBody: []byte("slow down")}
	tr.ObserveUnrecorded(x)
	x.TaskID = ""
	tr.ObserveUnrecorded(x)
	if primary != 0 || len(seen) != 1 {
		t.Fatalf("primary observer %d times, others got %+v", primary, seen)
	}
	if o := seen[0]; o.TaskID != "7" || o.IntentID != 3 || o.Status != 429 || o.Host != "app.example.com" || o.RespHeader.Get("Retry-After") != "60" || string(o.RespBody) != "slow down" {
		t.Errorf("observed %+v", o)
	}
	var n int
	if err := tr.db.QueryRow(`SELECT count(*) FROM exchanges`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d exchanges stored, %v", n, err)
	}
}
