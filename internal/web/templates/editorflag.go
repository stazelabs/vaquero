package templates

import "context"

// editorFlag records that a page drew a MarkdownEditor, so the shell loads
// the editor bundle at the end of its body (AD-R6). The component sets it
// while the page renders; the shell reads it after its children.
type editorFlag struct{ used bool }

type editorFlagKey struct{}

// WithEditorFlag gives a page render the flag MarkdownEditor sets. A
// fragment rendered without it loads nothing: the page it goes into
// already did.
func WithEditorFlag(ctx context.Context) context.Context {
	return context.WithValue(ctx, editorFlagKey{}, &editorFlag{})
}

// markEditor notes that the page holds an editor.
func markEditor(ctx context.Context) {
	if f, ok := ctx.Value(editorFlagKey{}).(*editorFlag); ok {
		f.used = true
	}
}

// editorUsed reports whether the page drew an editor.
func editorUsed(ctx context.Context) bool {
	f, ok := ctx.Value(editorFlagKey{}).(*editorFlag)
	return ok && f.used
}
