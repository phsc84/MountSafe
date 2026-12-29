package screen

// RunsHeight is the height of the list of backups when it shares room with
// the list of folders below it: as the user dragged it, or three fifths of
// room until then (dragged is 0). Both lists keep least, or half of room each
// if there isn't enough for that.
func RunsHeight(room, dragged, least int32) int32 {
	want := dragged
	if want == 0 {
		want = room * 3 / 5
	}
	least = min(least, room/2)
	return max(min(want, room-least), least)
}
