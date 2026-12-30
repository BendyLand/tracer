package store

type Store struct{ items map[string]Item }

func New() *Store { return &Store{items: map[string]Item{}} }

func (s *Store) Put(i Item) { s.items[i.ID] = i }
