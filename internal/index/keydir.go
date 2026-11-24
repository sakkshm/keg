package index

type KeyEntry struct {
	FileID     uint32
	RecordPosn uint64
	ValSize    uint32
	Timestamp  uint64
}

type KeyDir struct {
	entries map[string]KeyEntry
}

func NewKeyDir() *KeyDir {
	return &KeyDir{
		entries: make(map[string]KeyEntry),
	}
}

func (kd *KeyDir) Put(key string, entry KeyEntry) {
	if kd == nil {
		return
	}
	if kd.entries == nil {
		kd.entries = make(map[string]KeyEntry)
	}
	kd.entries[key] = entry
}

func (kd *KeyDir) Get(key string) (KeyEntry, bool) {
	if kd == nil {
		return KeyEntry{}, false
	}
	entry, ok := kd.entries[key]
	return entry, ok
}

func (kd *KeyDir) Delete(key string) {
	if kd == nil || kd.entries == nil {
		return
	}
	delete(kd.entries, key)
}

func (kd *KeyDir) Len() int {
	if kd == nil || kd.entries == nil {
		return 0
	}
	return len(kd.entries)
}

func (kd *KeyDir) Keys() []string {
	if kd == nil || kd.entries == nil {
		return nil
	}
	keys := make([]string, 0, len(kd.entries))
	for key := range kd.entries {
		keys = append(keys, key)
	}
	return keys
}
