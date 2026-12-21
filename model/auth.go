package model

import (
	"maragu.dev/glue/model"
)

type UserID = model.UserID

type User struct {
	ID      UserID
	Created Time
	Updated Time
	Name    string
	Active  bool
}

type Role = model.Role

const (
	RoleAdmin Role = "admin"
)

type Permission = model.Permission
