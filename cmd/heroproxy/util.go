package main

import "strconv"

func itoa(n int) string      { return strconv.Itoa(n) }
func boolText(b bool) string { return strconv.FormatBool(b) }
