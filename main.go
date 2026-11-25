package main

import (
	"fmt"
	"log"

	"github.com/sakkshm/keg/pkg/keg"
)

func main() {
	db, err := keg.Open(keg.DefaultOptions())
	if err != nil {
		log.Fatal(err)
	}

	// pairs := []struct {
	// 	key   string
	// 	value string
	// }{
	// 	{"hello", "world"},
	// 	{"language", "keg"},
	// 	{"status", "ok"},
	// }
	// for _, pair := range pairs {
	// 	if err := db.Put(pair.key, []byte(pair.value)); err != nil {
	// 		log.Fatal(err)
	// 	}
	// }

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

	// if err := db.Delete("status"); err != nil {
	// 	log.Fatal(err)
	// }
	// keys, err = db.Keys()
	// if err != nil {
	// 	log.Fatal(err)
	// }
	// fmt.Printf("after delete: %v\n", keys)

	if err := db.Close(); err != nil {
		log.Fatal(err)
	}
}
