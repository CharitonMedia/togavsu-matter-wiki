package matterwiki

import (
	"fmt"
	"sync/atomic"
)

var idSeq atomic.Uint64

func (s *Server) id() string {
	n := idSeq.Add(uint64(one))
	ms := s.now().UnixMilli()
	return fmt.Sprintf("%d-%x-%x", ms, ms&0xffff, n)
}
