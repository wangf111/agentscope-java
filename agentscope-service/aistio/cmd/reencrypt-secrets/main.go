// Copyright 2024-2026 the original author or authors.
// Licensed under the Apache License, Version 2.0.

// Command reencrypt-secrets idempotently migrates legacy secret ciphertexts and
// newly encrypted columns in cp.* to BUILDER_VAULT_MASTER_KEY (ASV1 envelope).
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spring-ai-alibaba/aistio/internal/product"
	"github.com/spring-ai-alibaba/aistio/internal/secretcrypto"
)

func main() {
	dryRun := flag.Bool("dry-run", false, "Scan and report rows needing re-encryption without modifying the database")
	flag.Parse()

	dsn := strings.TrimSpace(os.Getenv("AISTIO_POSTGRES_DSN"))
	if dsn == "" {
		dsn = strings.TrimSpace(os.Getenv("DATABASE_URL"))
	}
	if dsn == "" {
		fmt.Fprintln(os.Stderr, "error: AISTIO_POSTGRES_DSN or DATABASE_URL is required")
		os.Exit(2)
	}
	masterKey := strings.TrimSpace(os.Getenv("BUILDER_VAULT_MASTER_KEY"))
	if masterKey == "" {
		fmt.Fprintln(os.Stderr, "error: BUILDER_VAULT_MASTER_KEY is required")
		os.Exit(2)
	}
	legacyJWT := strings.TrimSpace(os.Getenv("BUILDER_JWT_SECRET"))

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	db, err := product.OpenDB(ctx, dsn)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: open db: %v\n", err)
		os.Exit(1)
	}
	defer db.Close()

	kr := secretcrypto.NewKeyRing(masterKey, legacyJWT)
	rep, err := product.ReencryptAllSecrets(ctx, db, kr, *dryRun)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: reencrypt: %v\n", err)
		os.Exit(1)
	}
	enc, _ := json.MarshalIndent(rep, "", "  ")
	fmt.Println(string(enc))
	if rep.Errors > 0 {
		os.Exit(1)
	}
}
