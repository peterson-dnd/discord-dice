package dice

import (
	crand "crypto/rand"
	"encoding/binary"
	"math/big"
	"math/rand"
	"sync"
	"time"
)

// RNG abstracts random integer generation for deterministic testing.
type RNG interface {
	// Int63n returns a uniform pseudo-random integer in [0, n).
	Int63n(n int64) int64
	// BigInt returns a uniform pseudo-random integer in [0, max).
	BigInt(max *big.Int) *big.Int
}

type pooledRNG struct {
	pool sync.Pool
}

var globalRNG = newPooledRNG()

func newPooledRNG() *pooledRNG {
	return &pooledRNG{
		pool: sync.Pool{
			New: func() interface{} {
				return rand.New(rand.NewSource(cryptoSeed()))
			},
		},
	}
}

func cryptoSeed() int64 {
	var buf [8]byte
	if _, err := crand.Read(buf[:]); err == nil {
		return int64(binary.LittleEndian.Uint64(buf[:]))
	}
	return time.Now().UnixNano()
}

// DefaultRNG returns the shared lock-free pooled RNG.
func DefaultRNG() RNG {
	return globalRNG
}

func (p *pooledRNG) Int63n(n int64) int64 {
	r := p.pool.Get().(*rand.Rand)
	v := r.Int63n(n)
	p.pool.Put(r)
	return v
}

func (p *pooledRNG) BigInt(max *big.Int) *big.Int {
	r := p.pool.Get().(*rand.Rand)
	v := new(big.Int).Rand(r, max)
	p.pool.Put(r)
	return v
}

// borrow returns a raw *rand.Rand for hot loops to avoid per-die pool Get/Put overhead.
func (p *pooledRNG) borrow() *rand.Rand {
	return p.pool.Get().(*rand.Rand)
}

func (p *pooledRNG) release(r *rand.Rand) {
	p.pool.Put(r)
}
