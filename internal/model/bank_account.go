package model

type BankAccount struct {
	ID            string  `json:"id"`
	AccountHolder string  `json:"accountHolder"`
	Balance       float64 `json:"balance"`
	Currency      string  `json:"currency"`
}
