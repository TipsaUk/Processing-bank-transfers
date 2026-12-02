package model

import "time"

type Transaction struct {
	ID          string    `json:"transactionId"`
	FromAccount string    `json:"fromAccount"`
	ToAccount   string    `json:"toAccount"`
	Amount      float64   `json:"amount"`
	Timestamp   time.Time `json:"timestamp"`
	Status      string    `json:"status"`
}
