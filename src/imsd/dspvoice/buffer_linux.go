package dspvoice

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

// The DSP reads and writes PCM in memory shared with Linux. The pages come
// from the kernel's audio heap; a small kernel module (mudi_voicemem) lends
// them to the modem for the life of the graph and tells this process their
// physical address.

const (
	heapNode = "/dev/dma_heap/qcom,audio"
	lendNode = "/dev/mudi-voicemem"

	ioctlHeapAlloc = 0xC0184800 // DMA_HEAP_IOCTL_ALLOC
	ioctlBufSync   = 0x40086200 // DMA_BUF_IOCTL_SYNC
	ioctlLend      = 0xC0185601 // VOICEMEM_LEND
	ioctlReclaim   = 0x5602     // VOICEMEM_RECLAIM

)

// Buffer is the shared memory of one graph.
type Buffer struct {
	control, fd int
	mem         []byte
	Physical    uint32
	shared      bool
}

func ioctl(fd int, req uintptr, arg unsafe.Pointer) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), req, uintptr(arg)); e != 0 {
		return e
	}
	return nil
}

// NewBuffer allocates size bytes (whole pages, at most 64 KiB). The modem
// has no access to them until Share.
func NewBuffer(size int) (*Buffer, error) {
	if size < 4096 || size > 65536 || size%4096 != 0 {
		return nil, fmt.Errorf("buffer of %d bytes: whole pages up to 64 KiB", size)
	}
	b := &Buffer{control: -1, fd: -1}
	var err error
	if b.control, err = syscall.Open(lendNode, syscall.O_RDWR|syscall.O_CLOEXEC, 0); err != nil {
		return nil, fmt.Errorf("%s (is the mudi_voicemem module loaded?): %w", lendNode, err)
	}
	fail := func(what string, err error) (*Buffer, error) {
		b.Close()
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	heap, err := os.Open(heapNode)
	if err != nil {
		return fail("audio heap", err)
	}
	alloc := struct {
		Len       uint64
		FD, Flags uint32
		Heap      uint64
	}{Len: uint64(size), Flags: syscall.O_RDWR | syscall.O_CLOEXEC}
	err = ioctl(int(heap.Fd()), ioctlHeapAlloc, unsafe.Pointer(&alloc))
	heap.Close()
	if err != nil {
		return fail("allocate from the audio heap", err)
	}
	b.fd = int(alloc.FD)
	if b.mem, err = syscall.Mmap(b.fd, 0, size, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED); err != nil {
		return fail("map the buffer", err)
	}
	return b, nil
}

// Size is the buffer's length.
func (b *Buffer) Size() int { return len(b.mem) }

func (b *Buffer) sync(flags uint64) {
	ioctl(b.fd, ioctlBufSync, unsafe.Pointer(&flags))
}

// Write copies data in at off.
func (b *Buffer) Write(off int, data []byte) error {
	if off < 0 || off+len(data) > len(b.mem) {
		return errors.New("write outside the buffer")
	}
	b.sync(2) // start, write
	copy(b.mem[off:], data)
	b.sync(6) // end, write
	return nil
}

// Read copies n bytes out from off.
func (b *Buffer) Read(off, n int) ([]byte, error) {
	if off < 0 || n < 0 || off+n > len(b.mem) {
		return nil, errors.New("read outside the buffer")
	}
	out := make([]byte, n)
	b.sync(1) // start, read
	copy(out, b.mem[off:])
	b.sync(5) // end, read
	return out, nil
}

// Share lends the pages to the modem and learns their physical address.
func (b *Buffer) Share() error {
	req := struct {
		FD      int32
		_       uint32
		Address uint64
		Size    uint64
	}{FD: int32(b.fd)}
	if err := ioctl(b.control, ioctlLend, unsafe.Pointer(&req)); err != nil {
		return fmt.Errorf("lend the buffer to the modem: %w", err)
	}
	b.shared = true
	if req.Size != uint64(len(b.mem)) || req.Address%4096 != 0 || req.Address+req.Size > 1<<32 {
		return fmt.Errorf("the buffer was lent at %#x+%d, expected %d bytes below 4 GiB", req.Address, req.Size, len(b.mem))
	}
	b.Physical = uint32(req.Address)
	return nil
}

// Unshare takes the pages back. Only after the DSP has unmapped them.
func (b *Buffer) Unshare() error {
	if !b.shared {
		return nil
	}
	if err := ioctl(b.control, ioctlReclaim, nil); err != nil {
		return fmt.Errorf("take the buffer back from the modem: %w", err)
	}
	b.shared = false
	return nil
}

// Shared tells whether the modem still has access.
func (b *Buffer) Shared() bool { return b.shared }

// Close frees the buffer. While it is still shared the kernel module keeps
// the pages: they must not return to the heap with the DSP able to touch
// them.
func (b *Buffer) Close() {
	if b.mem != nil {
		syscall.Munmap(b.mem)
		b.mem = nil
	}
	if b.control >= 0 {
		syscall.Close(b.control)
		b.control = -1
	}
	if b.fd >= 0 {
		syscall.Close(b.fd)
		b.fd = -1
	}
}

func u32(b []byte) uint32 { return binary.LittleEndian.Uint32(b) }
