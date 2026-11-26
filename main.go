package main

import (
	"fmt"
	"log"
	"os"

	"github.com/sakkshm/keg/pkg/keg"
)

func main() {
	opts := keg.DefaultOptions()
	opts.MaxSegmentSize = 64

	db, err := keg.Open(opts)
	if err != nil {
		log.Fatal(err)
	}

	pairs := []struct {
		key   string
		value string
	}{
		{"hello", "world"},
		{"language", "keg"},
		{"status", "ok"},
	}
	for _, pair := range pairs {
		if err := db.Put(pair.key, []byte(pair.value)); err != nil {
			log.Fatal(err)
		}
	}

	entries, err := os.ReadDir(opts.Dir)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("files:")
	for _, entry := range entries {
		fmt.Println(entry.Name())
	}

	// Compaction is caller-controlled; call it when the DB is idle.
	if err := db.Merge(); err != nil {
		log.Fatal(err)
	}
	fmt.Println("merged")

	keys, err := db.Keys()
	if err != nil {
		log.Fatal(err)
	}
	for _, key := range keys {
		value, err := db.Get(key)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("%s = %s\n", key, value)
	}

	if err := db.Delete("status"); err != nil {
		log.Fatal(err)
	}
	keys, err = db.Keys()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("after delete: %v\n", keys)

	if err := db.Close(); err != nil {
		log.Fatal(err)
	}
}
