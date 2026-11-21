package main

import (
	"processing-bank-transfers/internal/config"
	"processing-bank-transfers/internal/db"
	"processing-bank-transfers/internal/repository/postgres"
	"processing-bank-transfers/internal/server"
	"processing-bank-transfers/internal/service"
)

func main() {
	cfg := config.Load()
	database := db.InitDB(cfg.DBConnString())
	defer database.Close()

	bank := service.NewBankingService(postgres.New(database))
	server.New(bank, cfg.ServerPort).Start()
}
