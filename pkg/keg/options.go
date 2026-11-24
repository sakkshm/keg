package keg

const defaultMaxSegmentSize = 64 << 20
const defaultDirName = "data"

type Options struct {
	MaxSegmentSize uint64
	SyncOnPut      bool
	Dir            string
}

func DefaultOptions() *Options {
	return &Options{
		MaxSegmentSize: defaultMaxSegmentSize,
		SyncOnPut:      false,
		Dir:            defaultDirName,
	}
}
