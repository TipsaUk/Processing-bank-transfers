package main

import (
	"log"
	"processing-bank-transfers/internal/config"
	"processing-bank-transfers/internal/db"
	"processing-bank-transfers/internal/migration"
)

func main() {
	cfg := config.Load()

	database := db.InitDB(cfg.DBConnString())

	defer database.Close()

	if err := migration.Run(database, "migrations"); err != nil {
		log.Fatal(err)
	}

	log.Println("Migrations applied successfully")
}
