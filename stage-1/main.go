package main

import (
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
)

func main() {
	dir := os.Getenv("DATA_DIR")
	if dir == "" {
		dir = "/data"
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		log.Fatal(err)
	}
	store, err := openStore(filepath.Join(dir, "state.json"))
	if err != nil {
		log.Fatal(err)
	}
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	if _, err := strconv.Atoi(port); err != nil {
		log.Fatalf("invalid PORT: %v", err)
	}
	log.Fatal(http.ListenAndServe(":"+port, newServer(store)))
}
