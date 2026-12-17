package browser

import "testing"

func TestParsePageState(t *testing.T) {
	st := parsePageState(`{"local_storage":[["feature:grid-v2","on"],["auth_token","(hidden)"]],"session_storage":[],"service_workers":["http://localhost:5173/"],"caches":["app-v1"]}`)
	if st == nil || len(st.LocalStorage) != 2 || st.LocalStorage[0] != [2]string{"feature:grid-v2", "on"} ||
		len(st.ServiceWorkers) != 1 || st.Caches[0] != "app-v1" {
		t.Fatalf("unexpected state: %+v", st)
	}
	if parsePageState(`{"local_storage":[],"session_storage":[],"service_workers":[],"caches":[]}`) != nil {
		t.Fatal("empty state should be omitted")
	}
	if parsePageState(42) != nil || parsePageState("not json") != nil {
		t.Fatal("bad values should be ignored")
	}
}
