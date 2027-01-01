package domain

import "time"

// profileSchema lets person and organization profiles share field-wise patching and merge filling.
type profileSchema[P any, F comparable] struct {
	fields    []F
	copies    map[F]func(dst *P, src P)
	equal     func(a, b P) bool
	normalize func(p P, today time.Time) (P, error)
}

func (s profileSchema[P, F]) apply(current P, fields []F, values P) P {
	return applyFields(s.copies, current, fields, values)
}

// applyFields returns current with each of fields copied from values.
func applyFields[P any, F comparable](copies map[F]func(dst *P, src P), current P, fields []F, values P) P {
	next := current
	for _, field := range fields {
		if copyField, ok := copies[field]; ok {
			copyField(&next, values)
		}
	}
	return next
}

func (s profileSchema[P, F]) only(p P, field F) P {
	var out P
	s.copies[field](&out, p)
	return out
}

func (s profileSchema[P, F]) fieldEmpty(p P, field F) bool {
	var zero P
	return s.equal(s.only(p, field), zero)
}

// fillField copies field from source when it is empty in target and set in source, and reports false with target
// unchanged when there is nothing to copy or the copy would make the profile invalid.
func (s profileSchema[P, F]) fillField(target, source P, field F, today time.Time) (P, bool) {
	if !s.fieldEmpty(target, field) || s.fieldEmpty(source, field) {
		return target, false
	}
	candidate := target
	s.copies[field](&candidate, source)
	normalized, err := s.normalize(candidate, today)
	if err != nil {
		return target, false
	}
	return normalized, true
}

// fill fills each empty target field from the first source whose value keeps the profile valid.
func (s profileSchema[P, F]) fill(target P, sources []P, today time.Time) P {
	out := target
	for _, field := range s.fields {
		for _, source := range sources {
			if next, filled := s.fillField(out, source, field, today); filled {
				out = next
				break
			}
		}
	}
	return out
}
