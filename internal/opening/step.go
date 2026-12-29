package opening

// Stage is a part of the opening.
type Stage int

const (
	// Finding looks for the part files and opens them.
	Finding Stage = iota
	// Unlocking asks for the keys and derives them.
	Unlocking
	// Reading decrypts and checks the file lists.
	Reading
	// Showing puts the folders together; the drive is next.
	Showing
)

// Step is how far an opening has come. All but Stage is set only while
// Reading, the one stage whose length is known.
type Step struct {
	Stage Stage
	// Folder is the folder whose list is being read, Index its number among
	// Count lists. The list of a full backup is one of its own.
	Folder       string
	Index, Count int
	// Done and Total are the bytes of the lists read so far, and of all.
	Done, Total int64
}
