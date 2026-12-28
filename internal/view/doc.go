// Package view shows opened backup sets as folders and files (spec 4): the
// tree from their file lists, and the content of each file from the data
// section it is in, checked against its checksum (spec 5). It knows no
// driver; Tree implements winfsp.FS.
package view
