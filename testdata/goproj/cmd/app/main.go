package main

import "example.com/gp/internal/store"

func main() {
	s := store.New()
	s.Put(store.Item{ID: "a"})
}
