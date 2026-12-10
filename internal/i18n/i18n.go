// Package i18n marks English texts the browser translates by exact match,
// such as API error messages. T returns s unchanged; web/scripts/i18n.mjs
// collects every i18n.T("…") literal into the base catalog. Values that
// change (a nick, a size) must not be part of such a text: use a
// placeholder-free sentence, or a status line built with core's tr().
package i18n

// T marks s as translatable. Only plain string literals are collected.
func T(s string) string { return s }
