package keg_test

import (
	"fmt"
	"sync"
	"testing"
)

func TestConcurrentGetPutKeysAndMerge(t *testing.T) {
	db, _ := openTestDB(t, 64)

	for i := 0; i < 8; i++ {
		if err := db.Put(fmt.Sprintf("seed-%d", i), []byte("value")); err != nil {
			t.Fatalf("Put seed %d: %v", i, err)
		}
	}

	stop := make(chan struct{})
	readerDone := make(chan struct{})
	errCh := make(chan error, 16)

	go func() {
		defer close(readerDone)
		for {
			select {
			case <-stop:
				return
			default:
			}
			keys, err := db.Keys()
			if err != nil {
				errCh <- err
				return
			}
			for _, key := range keys {
				if _, err := db.Get(key); err != nil {
					errCh <- err
					return
				}
			}
		}
	}()

	var writeWG sync.WaitGroup
	for w := 0; w < 4; w++ {
		writeWG.Add(1)
		go func(w int) {
			defer writeWG.Done()
			for i := 0; i < 10; i++ {
				key := fmt.Sprintf("w%d-%d", w, i)
				if err := db.Put(key, []byte("value")); err != nil {
					errCh <- err
					return
				}
			}
		}(w)
	}
	writeWG.Wait()

	if err := db.Merge(); err != nil {
		errCh <- err
	}
	close(stop)
	<-readerDone
	close(errCh)
	for err := range errCh {
		t.Errorf("concurrent operation: %v", err)
	}

	keys, err := db.Keys()
	if err != nil {
		t.Fatalf("Keys after merge: %v", err)
	}
	if len(keys) != 48 {
		t.Fatalf("Keys after merge = %d, want 48", len(keys))
	}

	for i := 0; i < 8; i++ {
		key := fmt.Sprintf("seed-%d", i)
		got, err := db.Get(key)
		if err != nil {
			t.Fatalf("Get %q: %v", key, err)
		}
		if string(got) != "value" {
			t.Fatalf("Get %q = %q, want value", key, got)
		}
	}
	for w := 0; w < 4; w++ {
		for i := 0; i < 10; i++ {
			key := fmt.Sprintf("w%d-%d", w, i)
			got, err := db.Get(key)
			if err != nil {
				t.Fatalf("Get %q: %v", key, err)
			}
			if string(got) != "value" {
				t.Fatalf("Get %q = %q, want value", key, got)
			}
		}
	}
}
