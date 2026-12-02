package templates

import "strconv"

// editing is whether the brief's editor is open: asked for, or no brief yet.
func (v BriefView) editing() bool { return v.Edit || v.Current == nil }

// briefTitle is the Brief part's heading: "Brief", with the revision shown.
func briefTitle(v BriefView) string {
	switch {
	case v.Shown != nil:
		return "Brief · rev " + strconv.FormatInt(v.Shown.Revision, 10)
	case v.Current != nil:
		return "Brief · rev " + strconv.FormatInt(v.Current.Revision, 10)
	}
	return "Brief"
}
