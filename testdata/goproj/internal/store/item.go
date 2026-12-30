package store

type Item struct{ ID string }

func validID(id string) bool { return id != "" }
