package main

import (
	"fmt"
	"time"

	"github.com/sakkshm/keg/internal/codec"
)

func main() {

	var key = "user:1001"
	var value = "Name Saksham"

	var dr = codec.DataRecord{
		Header: codec.Header{
			Timestamp: uint64(time.Now().UnixNano()),
			KeySize:   uint32(len(key)),
			ValSize:   uint32(len(value)),
		},

		Key:   key,
		Value: []byte(value),
	}

	raw, _ := dr.Encode()
	fmt.Println(raw)

	var newDR codec.DataRecord
	newDR.Decode(raw)
	fmt.Println(newDR)
}
