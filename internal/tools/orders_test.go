package tools

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestListOrders(t *testing.T) {
	store, err := LoadOrders("../../data")
	if err != nil {
		t.Fatal(err)
	}
	before := append([]Order(nil), store.ordersByUserID["u_ok"]...)
	orders, err := store.ListOrders("u_ok")
	if err != nil || len(orders) != 10 || orders[0].OrderID != "u_ok_o9" {
		t.Fatalf("orders: %+v, %v", orders, err)
	}
	for i, order := range orders {
		if i > 0 && orders[i-1].Date < order.Date {
			t.Fatal("orders not newest first")
		}
		if order.OrderID == "u_ok_inj" && order.Note != before[1].Note {
			t.Fatal("note was altered")
		}
	}
	orders[0].TotalTRY = 0
	orders[1].Note = "changed"
	if !reflect.DeepEqual(before, store.ordersByUserID["u_ok"]) {
		t.Fatal("read changed stored orders")
	}
	empty, err := store.ListOrders("u_lowbalance")
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("empty orders: %+v, %v", empty, err)
	}
	if _, err := store.ListOrders("missing"); err == nil {
		t.Fatal("missing user accepted")
	}
}

func TestLoadOrdersInvalid(t *testing.T) {
	valid := `{"order_id":"o1","date":"2026-08-19","restaurant":"Cafe","total_try":0,"status":"received","note":""}`
	for _, data := range []string{"{", "null", "{}", `{"u":null}`, `{"":[]}`, `{"u":[{}]}`, `{"u":[` + valid + `,` + valid + `]}`, `{"u":[{"order_id":"o","restaurant":"Cafe","status":"received","date":"bad"}]}`, `{"u":[{"order_id":"o","restaurant":"Cafe","status":"received","date":"2026-08-19","total_try":-1}]}`} {
		t.Run(data, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "orders.json"), []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadOrders(dir); err == nil {
				t.Fatal("invalid data accepted")
			}
		})
	}
	if _, err := LoadOrders(t.TempDir()); err == nil {
		t.Fatal("missing file accepted")
	}
}
