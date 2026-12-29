// Package blocks reads any place in the data section of a backup set (spec
// 5): single blocks of its encrypted stream, each checked before a byte of it
// is used, through part files that stay open, so that nobody can delete them
// (spec 6.1), and a cache of decrypted blocks.
//
// It repeats the layout of a block of RestoreSafe's cryptox and container
// (core spec 4.5); the tests compare it with them.
package blocks
