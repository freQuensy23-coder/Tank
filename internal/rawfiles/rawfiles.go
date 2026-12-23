package rawfiles

import (
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
)

type Store struct{ dataDir string }

func New(dataDir string) *Store
func ItemPath(sourceID, itemID string, observedAt time.Time) (string, error)
func (s *Store) WriteItem(sourceID, itemID string, observedAt time.Time, payload []byte) (ref, sha string, err error)
func (s *Store) ReadItem(ref string) ([]byte, error)
func (s *Store) WriteBundle(bundle record.Record) (digest, ref string, err error)
func (s *Store) ReadBundle(ref string) (record.Record, error)
func WriteAtomic(path string, data []byte, perm uint32) error
