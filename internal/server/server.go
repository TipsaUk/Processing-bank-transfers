package server

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"log/slog"
	"net/http"
	"os"
	"strings"

	"processing-bank-transfers/internal/model"
	"processing-bank-transfers/internal/repository"
	"processing-bank-transfers/internal/service"
)

type Server struct {
	bank   service.BankingService
	port   string
	logger *slog.Logger
}

func New(bank service.BankingService, port string) *Server {
	level := slog.LevelInfo
	if strings.EqualFold(os.Getenv("LOG_LEVEL"), "debug") {
		level = slog.LevelDebug
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
	return &Server{bank: bank, port: port, logger: logger}
}

func (s *Server) Start() {
	addr := ":" + s.port
	log.Println("Server started on", addr)
	log.Fatal(http.ListenAndServe(addr, s.Handler()))
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "OK")
	})
	mux.HandleFunc("POST /accounts", s.createAccount)
	mux.HandleFunc("GET /accounts/{id}/balance", s.balance)
	mux.HandleFunc("POST /transactions", s.transfer)
	mux.HandleFunc("GET /transactions/{accountId}", s.history)
	return s.logRequests(mux)
}

func (s *Server) createAccount(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Holder   string `json:"accountHolder"`
		Currency string `json:"currency"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	id, err := s.bank.CreateAccount(r.Context(), req.Holder, req.Currency)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, model.BankAccount{ID: id, AccountHolder: req.Holder, Currency: req.Currency})
}

func (s *Server) balance(w http.ResponseWriter, r *http.Request) {
	balance, err := s.bank.GetBalance(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]float64{"balance": balance})
}

func (s *Server) transfer(w http.ResponseWriter, r *http.Request) {
	var req struct {
		From   string  `json:"fromAccount"`
		To     string  `json:"toAccount"`
		Amount float64 `json:"amount"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.From == "" || req.To == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "fromAccount and toAccount are required"})
		return
	}
	result, err := s.bank.Transfer(r.Context(), req.From, req.To, req.Amount)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, result)
}

func (s *Server) history(w http.ResponseWriter, r *http.Request) {
	history, err := s.bank.GetTransactionHistory(r.Context(), r.PathValue("accountId"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, history)
}

func readJSON(w http.ResponseWriter, r *http.Request, dest any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if decoder.Decode(dest) != nil || decoder.Decode(new(any)) != io.EOF {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "expected a single valid JSON object"})
		return false
	}
	return true
}

func writeError(w http.ResponseWriter, err error) {
	var status int
	switch {
	case errors.Is(err, repository.ErrAccountNotFound):
		status = http.StatusNotFound
	case errors.Is(err, service.ErrInsufficientFunds):
		status = http.StatusConflict
	case errors.Is(err, service.ErrInvalidAccount), errors.Is(err, service.ErrInvalidAmount), errors.Is(err, service.ErrSourceEqualsTarget):
		status = http.StatusBadRequest
	default:
		log.Printf("banking request failed: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
		return
	}
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Printf("writing JSON response: %v", err)
	}
}
