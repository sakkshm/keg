package main

import (
	"fmt"
	"log"
	"os"

	"github.com/sakkshm/keg/internal/storage"
)

func main() {
	dir := "data"
	err := os.Mkdir(dir, 0o777)
	if err != nil {
		log.Fatal(err)
	}

	seg, err := storage.OpenActiveSegment(dir, 1)
	if err != nil {
		log.Fatal(err)
	}
	defer seg.Close()

	blobs := [][]byte{
		[]byte("hello"),
		[]byte("world"),
		[]byte("keg"),
	}

	var positions []uint64
	for _, b := range blobs {
		pos, err := seg.Write(b)
		if err != nil {
			log.Fatal(err)
		}
		positions = append(positions, pos)
		fmt.Printf("wrote %q at offset %d\n", b, pos)
	}

	for i, pos := range positions {
		buf := make([]byte, len(blobs[i]))
		if err := seg.ReadAt(buf, pos); err != nil {
			log.Fatal(err)
		}
		fmt.Printf("read at offset %d: %q\n", pos, buf)
	}
}
