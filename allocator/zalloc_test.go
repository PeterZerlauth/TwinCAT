package zalloc

import (
	"sync"
	"testing"
)

func TestFixedBuffer(t *testing.T) {
	f := NewFixedBuffer(make([]byte, 32))
	a, _ := f.Alloc(8)
	b, _ := f.Alloc(8)
	if _, ok := f.Resize(a, 16); ok {
		t.Fatal("resized a non-last allocation")
	}
	b, ok := f.Resize(b, 24)
	if !ok {
		t.Fatal("resize failed")
	}
	if _, err := f.Alloc(1); err != ErrOutOfMemory {
		t.Fatal("expected OOM")
	}
	f.Free(b)
	if _, err := f.Alloc(24); err != nil {
		t.Fatal(err)
	}
}

func TestArena(t *testing.T) {
	a := NewArena(Heap{}, 64)
	defer a.Deinit()
	for _, n := range []int{0, 10, 100, 60} {
		if b, err := a.Alloc(n); err != nil || len(b) != n {
			t.Fatal(n, err)
		}
	}
	a.Reset()
	if len(a.chunks) != 1 {
		t.Fatal("chunks not released")
	}
}

func TestSharing(t *testing.T) {
	buf, _ := NewBuffer(NewPool(8), 1024)
	copy(buf.Bytes(), "hello")
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		v := buf.Slice(0, 5)
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer v.Release()
			if string(v.Data) != "hello" {
				t.Error("bad data")
			}
		}()
	}
	buf.Release()
	wg.Wait()
	if buf.Bytes() != nil {
		t.Fatal("not freed")
	}
}

var sink []byte

func BenchmarkHeap4K(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		sink = make([]byte, 4096)
	}
}

func BenchmarkPool4K(b *testing.B) {
	p := NewPool(8)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		sink, _ = p.Alloc(4096)
		p.Free(sink)
	}
}

func BenchmarkArena4K(b *testing.B) {
	a := NewArena(Heap{}, 1<<20)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		sink, _ = a.Alloc(4096)
		if i%200 == 199 {
			a.Reset()
		}
	}
}

func BenchmarkPool4KParallel(b *testing.B) {
	p := NewPool(1024)
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			x, _ := p.Alloc(4096)
			p.Free(x)
		}
	})
}
