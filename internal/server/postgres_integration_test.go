package server_test

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"processing-bank-transfers/internal/migration"
	"processing-bank-transfers/internal/model"
	"processing-bank-transfers/internal/repository/postgres"
	"processing-bank-transfers/internal/server"
	"processing-bank-transfers/internal/service"
)

// Each run gets a private schema, even when the database is shared by several tests.
func testDatabase(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DATABASE_URL to run the PostgreSQL integration test")
	}
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close() })
	var suffix [12]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("bank_test_%x", suffix)
	if _, err := admin.Exec("CREATE SCHEMA " + schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec("DROP SCHEMA " + schema + " CASCADE"); err != nil {
			t.Error(err)
		}
	})
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	params := u.Query()
	params.Set("search_path", schema)
	u.RawQuery = params.Encode()
	db, err := sql.Open("postgres", u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := migration.Run(db, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatal(err)
	}
	return db
}

func request(handler http.Handler, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w
}

func TestInvalidAccountJSON(t *testing.T) {
	handler := server.New(service.NewBankingService(nil), "").Handler()
	for _, body := range []string{"{", "{}", `{"accountHolder":"Alice","currency":"USD"} {}`, `{"accountHolder":"Alice","balance":50}`} {
		w := request(handler, "POST", "/accounts", body)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s: got %d: %s", body, w.Code, w.Body)
		}
	}
}

func TestTransfersWithPostgres(t *testing.T) {
	db := testDatabase(t)
	handler := server.New(service.NewBankingService(postgres.New(db)), "").Handler()
	call := func(method, path, body string, status int, dest any) {
		t.Helper()
		w := request(handler, method, path, body)
		if w.Code != status {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, w.Code, status, w.Body)
		}
		if status >= 400 {
			var failure struct {
				Error string `json:"error"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &failure); err != nil || failure.Error == "" {
				t.Fatalf("invalid error response: %s", w.Body)
			}
		}
		if dest != nil {
			if err := json.Unmarshal(w.Body.Bytes(), dest); err != nil {
				t.Fatal(err)
			}
		}
	}
	create := func(holder string) string {
		t.Helper()
		var acc model.BankAccount
		call("POST", "/accounts", fmt.Sprintf(`{"accountHolder":%q,"currency":"USD"}`, holder), 201, &acc)
		if acc.ID == "" || acc.Balance != 0 || acc.AccountHolder != holder || acc.Currency != "USD" {
			t.Fatalf("unexpected account: %+v", acc)
		}
		return acc.ID
	}
	balance := func(id string, want float64) {
		t.Helper()
		var response struct {
			Balance *float64 `json:"balance"`
		}
		call("GET", "/accounts/"+id+"/balance", "", 200, &response)
		if response.Balance == nil || *response.Balance != want {
			t.Fatalf("balance of %s: got %+v, want %v", id, response, want)
		}
	}
	transfer := func(from, to string, amount float64) string {
		return fmt.Sprintf(`{"fromAccount":%q,"toAccount":%q,"amount":%v}`, from, to, amount)
	}
	from, to := create("Alice"), create("Bob")
	var empty []model.Transaction
	call("GET", "/transactions/"+to, "", 200, &empty)
	if empty == nil || len(empty) != 0 {
		t.Fatalf("expected empty history array, got %#v", empty)
	}

	const missing = "00000000-0000-0000-0000-000000000000"
	call("GET", "/accounts/"+missing+"/balance", "", 404, nil)
	call("GET", "/transactions/"+missing, "", 404, nil)
	call("GET", "/accounts/bad-id/balance", "", 404, nil)
	call("POST", "/transactions", transfer(from, missing, 1), 404, nil)
	call("POST", "/transactions", transfer(missing, to, 1), 404, nil)
	call("POST", "/transactions", transfer(from, from, 1), 400, nil)
	call("POST", "/transactions", transfer(from, to, 0.001), 400, nil)
	call("POST", "/transactions", transfer(from, to, 1), 409, nil)

	if _, err := db.Exec("UPDATE accounts SET balance = 100 WHERE id = $1", from); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan *httptest.ResponseRecorder, 2)
	for i := 0; i < 2; i++ {
		go func() {
			<-start
			results <- request(handler, "POST", "/transactions", transfer(from, to, 80))
		}()
	}
	close(start)
	var completed service.TransferResult
	statuses := make(map[int]int)
	for i := 0; i < 2; i++ {
		w := <-results
		statuses[w.Code]++
		if w.Code == 201 {
			if err := json.Unmarshal(w.Body.Bytes(), &completed); err != nil {
				t.Fatal(err)
			}
		}
	}
	if statuses[201] != 1 || statuses[409] != 1 || completed.Status != "completed" || completed.TransactionID == "" {
		t.Fatalf("competing transfers: statuses %v, result %+v", statuses, completed)
	}
	balance(from, 20)
	balance(to, 80)

	// Reject only the ledger insert to prove that both preceding balance updates roll back.
	if _, err := db.Exec("ALTER TABLE transactions ADD CHECK (amount <> 1.23)"); err != nil {
		t.Fatal(err)
	}
	call("POST", "/transactions", transfer(to, from, 1.23), 500, nil)
	balance(from, 20)
	balance(to, 80)
	for _, id := range []string{from, to} {
		var history []struct {
			ID        string    `json:"transactionId"`
			From      string    `json:"fromAccount"`
			To        string    `json:"toAccount"`
			Amount    float64   `json:"amount"`
			Timestamp time.Time `json:"timestamp"`
			Status    string    `json:"status"`
		}
		call("GET", "/transactions/"+id, "", 200, &history)
		if len(history) != 1 {
			t.Fatalf("history for %s: %+v", id, history)
		}
		tx := history[0]
		if tx.ID != completed.TransactionID || tx.Amount != 80 || tx.From != from || tx.To != to || tx.Status != "completed" || tx.Timestamp.IsZero() {
			t.Fatalf("unexpected persisted transaction: %+v", tx)
		}
	}

	third := create("Charlie")
	var second service.TransferResult
	call("POST", "/transactions", transfer(to, third, 0.29), 201, &second)
	balance(to, 79.71)
	balance(third, 0.29)
	for id, want := range map[string][]string{
		from: {completed.TransactionID}, to: {second.TransactionID, completed.TransactionID}, third: {second.TransactionID},
	} {
		var history []model.Transaction
		call("GET", "/transactions/"+id, "", 200, &history)
		if len(history) != len(want) {
			t.Fatalf("history for %s: got %v, want %v", id, history, want)
		}
		for i, tx := range history {
			if tx.ID != want[i] {
				t.Fatalf("history for %s at %d: got %s, want %s", id, i, tx.ID, want[i])
			}
		}
	}
}
