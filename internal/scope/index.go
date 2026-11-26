package scope

import "reliance/internal/format"

func canonical(v format.Value) []byte { return format.Canonical(v) }

// Contains reports whether v is in the set of d. It does no arithmetic on
// counts, so it works for a description of any size.
func (d *Desc) Contains(v format.Value) bool {
	switch d.form {
	case formValues:
		_, ok := d.indexOf[string(canonical(v))]
		return ok
	case formBool:
		_, ok := v.AsBool()
		return ok
	case formInt:
		n, ok := v.AsInt()
		return ok && n >= d.min && n <= d.max
	case formString:
		s, ok := v.AsString()
		if !ok || !d.lengthFits(len(s)) {
			return false
		}
		for i := 0; i < len(s); i++ {
			if s[i] >= 128 || d.position[s[i]] == 0 {
				return false
			}
		}
		return true
	case formList:
		items, ok := v.AsList()
		if !ok || !d.lengthFits(len(items)) {
			return false
		}
		for _, item := range items {
			if !d.item.Contains(item) {
				return false
			}
		}
		return true
	case formTuple:
		items, ok := v.AsList()
		if !ok || len(items) != len(d.parts) {
			return false
		}
		for i, item := range items {
			if !d.parts[i].Contains(item) {
				return false
			}
		}
		return true
	case formRecord:
		fields, ok := d.matchKeys(v)
		if !ok {
			return false
		}
		for i, f := range fields {
			if !d.parts[i].Contains(f.Value) {
				return false
			}
		}
		return true
	}
	return false
}

func (d *Desc) lengthFits(n int) bool {
	return uint64(n) >= d.minLen && uint64(n) <= d.maxLen
}

// matchKeys gives the fields of v when v is a record with exactly the keys
// of d. Both are in ascending key order.
func (d *Desc) matchKeys(v format.Value) ([]format.Field, bool) {
	fields, ok := v.AsRecord()
	if !ok || len(fields) != len(d.keys) {
		return nil, false
	}
	for i, f := range fields {
		if f.Key != d.keys[i] {
			return nil, false
		}
	}
	return fields, true
}

// shorterBefore gives the number of values whose length is from minLen to
// n - 1, with k choices for each part. These all come before a value of
// length n in the listing order.
// The loop runs once for each part of a value that is already in memory.
func (d *Desc) shorterBefore(k uint64, n int) uint64 {
	if k == 1 {
		return uint64(n) - d.minLen
	}
	total, p := uint64(0), uint64(1)
	for m := uint64(0); m < uint64(n); m++ {
		if m >= d.minLen {
			total += p
		}
		p *= k
	}
	return total
}

// Index gives the index of v in the listing order of d, and false when v is
// not in the set. Call it only when Count did not go over the limit, so the
// arithmetic fits.
func (d *Desc) Index(v format.Value) (uint64, bool) {
	switch d.form {
	case formValues:
		i, ok := d.indexOf[string(canonical(v))]
		return i, ok
	case formBool:
		b, ok := v.AsBool()
		if !ok {
			return 0, false
		}
		if b {
			return 1, true
		}
		return 0, true
	case formInt:
		n, ok := v.AsInt()
		if !ok || n < d.min || n > d.max {
			return 0, false
		}
		return uint64(n - d.min), true
	case formString:
		s, ok := v.AsString()
		if !ok || !d.lengthFits(len(s)) {
			return 0, false
		}
		k := uint64(len(d.alphabet))
		r := uint64(0)
		for i := 0; i < len(s); i++ {
			if s[i] >= 128 || d.position[s[i]] == 0 {
				return 0, false
			}
			r = r*k + uint64(d.position[s[i]]-1)
		}
		return d.shorterBefore(k, len(s)) + r, true
	case formList:
		items, ok := v.AsList()
		if !ok || !d.lengthFits(len(items)) {
			return 0, false
		}
		k := d.item.count
		r := uint64(0)
		for _, item := range items {
			p, ok := d.item.Index(item)
			if !ok {
				return 0, false
			}
			r = r*k + p
		}
		return d.shorterBefore(k, len(items)) + r, true
	case formTuple:
		items, ok := v.AsList()
		if !ok || len(items) != len(d.parts) {
			return 0, false
		}
		return d.mixedIndex(func(i int) format.Value { return items[i] })
	case formRecord:
		fields, ok := d.matchKeys(v)
		if !ok {
			return 0, false
		}
		return d.mixedIndex(func(i int) format.Value { return fields[i].Value })
	}
	return 0, false
}

// mixedIndex gives the index of a tuple or record whose part i is part(i):
// each part is one digit, with the count of its description as its base.
func (d *Desc) mixedIndex(part func(i int) format.Value) (uint64, bool) {
	r := uint64(0)
	for i, desc := range d.parts {
		p, ok := desc.Index(part(i))
		if !ok {
			return 0, false
		}
		r = r*desc.count + p
	}
	return r, true
}

// At gives the value with index i. Call it only with i below the count. For
// an index outside the set it gives null.
func (d *Desc) At(i uint64) format.Value {
	switch d.form {
	case formValues:
		if i >= uint64(len(d.values)) {
			return format.Null()
		}
		return d.values[i]
	case formBool:
		if i >= 2 {
			return format.Null()
		}
		return format.Bool(i == 1)
	case formInt:
		if i > uint64(d.max-d.min) {
			return format.Null()
		}
		v, err := format.Int(d.min + int64(i))
		if err != nil {
			return format.Null()
		}
		return v
	case formString:
		k := uint64(len(d.alphabet))
		n, rest, ok := d.lengthAt(k, i)
		if !ok {
			return format.Null()
		}
		out := make([]byte, n)
		for j := len(out) - 1; j >= 0; j-- {
			out[j] = d.alphabet[rest%k]
			rest /= k
		}
		v, err := format.String(string(out))
		if err != nil {
			return format.Null()
		}
		return v
	case formList:
		k := d.item.count
		n, rest, ok := d.lengthAt(k, i)
		if !ok {
			return format.Null()
		}
		out := make([]format.Value, n)
		for j := len(out) - 1; j >= 0; j-- {
			out[j] = d.item.At(rest % k)
			rest /= k
		}
		return format.List(out)
	case formTuple:
		return format.List(d.mixedAt(i))
	case formRecord:
		values := d.mixedAt(i)
		fields := make([]format.Field, len(values))
		for j, v := range values {
			fields[j] = format.Field{Key: d.keys[j], Value: v}
		}
		v, err := format.Record(fields)
		if err != nil {
			return format.Null()
		}
		return v
	}
	return format.Null()
}

// lengthAt finds the length of the value with index i, for a string or a
// list with k choices for each part. It gives the length and the index of
// the value among the values of that length.
func (d *Desc) lengthAt(k, i uint64) (uint64, uint64, bool) {
	if k == 1 {
		n := d.minLen + i
		if i > d.maxLen-d.minLen {
			return 0, 0, false
		}
		return n, 0, true
	}
	// k^minLen, which is the number of values of the shortest length.
	block := uint64(1)
	for m := uint64(0); m < d.minLen && block != saturated; m++ {
		block = mulSat(block, k)
	}
	for n := d.minLen; n <= d.maxLen; n++ {
		if i < block {
			return n, i, true
		}
		i -= block
		block = mulSat(block, k)
	}
	return 0, 0, false
}

// mixedAt gives the parts of the tuple or record with index i. The last part
// is the lowest digit.
func (d *Desc) mixedAt(i uint64) []format.Value {
	out := make([]format.Value, len(d.parts))
	for j := len(d.parts) - 1; j >= 0; j-- {
		c := d.parts[j].count
		out[j] = d.parts[j].At(i % c)
		i /= c
	}
	return out
}
