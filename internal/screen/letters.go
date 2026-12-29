package screen

// firstLetter is the letter the choice starts with (spec 3, MS-5).
const firstLetter = 'M'

// Letters lists the free drive letters, "M:" and those after it first, then
// those before it. used has a bit for each letter that is taken, A being the
// lowest. A and B are left to floppy drives, C to Windows.
func Letters(used uint32) []string {
	var free []string
	add := func(from, to rune) {
		for c := from; c <= to; c++ {
			if used&(1<<(c-'A')) == 0 {
				free = append(free, string(c)+":")
			}
		}
	}
	add(firstLetter, 'Z')
	add('D', firstLetter-1)
	return free
}
