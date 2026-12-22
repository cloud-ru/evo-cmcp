// SPDX-FileCopyrightText: 2026 ООО «Облачные технологии» (Cloud.ru)
// SPDX-License-Identifier: Apache-2.0

package tools

import (
	"strings"
)

// created is what names the resource a create makes. One of id, arg and
// none is set.
type created struct {
	// id is the field of the create's answer that holds the id the delete
	// takes, "a.b" for field b of object a.
	id string
	// lost is the field of lostCreate's answer that holds the id, when the
	// create's own answer was lost; "" for id.
	lost string
	// arg is the create's argument the delete takes instead of an id: a
	// secret is deleted by its path, an object by its key.
	arg string
	// none says why the create makes nothing a delete names.
	none string
	// list and field are the list tool and its array of resources, to find
	// the one named as the create's name: by stack steps (Decl.CreateName) and
	// in lostCreate's answer. listArgs are the create's arguments the list
	// takes too.
	list, field string
	listArgs    []string
	// Recovery requires positive lifecycle evidence even if the whole list omits it.
	requireStatus bool
	read          string
	// op is the *_operation polling tool for an async create that may return
	// an operation_id (including HTTP 202) before a resource ID is assigned.
	op string
	// delete is the tool that deletes it (Decl.Delete); "" for none.
	delete string
}

// declared reports whether c is a declaration: one of id, arg and none
// is set.
func (c created) declared() bool { return c.id != "" || c.arg != "" || c.none != "" }

// lostField is the field of lostCreate's answer that holds the id.
func (c created) lostField() string {
	if c.lost != "" {
		return c.lost
	}
	return c.id
}

// createdID is the id of what tool made, as its answer res gives it; ""
// when the answer names none (an error, or a create with arg or none).
func createdID(tool string, res map[string]any) string {
	c := decls[tool].Created
	if c.id == "" {
		return ""
	}
	for _, path := range []string{c.id, c.lostField()} {
		v := any(res)
		for _, k := range strings.Split(path, ".") {
			m, _ := v.(map[string]any)
			v = m[k]
		}
		if s, _ := v.(string); s != "" {
			return s
		}
	}
	return ""
}

// createdRef is what the delete of tool takes to delete what a successful
// call with args made: the id its answer res gives, or the argument that
// names it.
func createdRef(tool string, args, res map[string]any) string {
	if a := decls[tool].Created.arg; a != "" {
		return stringArg(args, a)
	}
	return createdID(tool, res)
}
