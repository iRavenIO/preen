package firewall

// ListSpec is one built-in list of the catalogue: its id, its category and
// whether it is on for a person who never chose. A geography list also has a
// name and the country it blocks, and no data file.
type ListSpec struct {
	ID, Category string
	Default      bool
	Name         string
	Country      string
}

// The categories of the lists, in the order the window shows them.
const (
	CategorySecurity  = "security"
	CategoryAds       = "ads"
	CategoryContent   = "content"
	CategoryGeography = "geography"
	CategoryCustom    = "custom"
)

// The actions of a list.
const (
	ListBlock = "block"
	ListAllow = "allow"
)

// catalogue is the table of section 17.2 of the firewall design, in its order,
// then the geography lists of section 18.3. The security lists and the
// geography lists are on for a person who never chose; the others are off.
var catalogue = []ListSpec{
	{ID: "malware", Category: CategorySecurity, Default: true},
	{ID: "phishing", Category: CategorySecurity, Default: true},
	{ID: "cryptomining", Category: CategorySecurity, Default: true},
	{ID: "trackers", Category: CategoryAds},
	{ID: "social", Category: CategoryContent},
	{ID: "gambling", Category: CategoryContent},
	{ID: "adult", Category: CategoryContent},
	{ID: "fakenews", Category: CategoryContent},
	{ID: "geo-kp", Category: CategoryGeography, Name: "North Korea", Country: "KP", Default: true},
	{ID: "geo-ir", Category: CategoryGeography, Name: "Iran", Country: "IR", Default: true},
}

// Catalogue gives the built-in lists in catalogue order.
func Catalogue() []ListSpec { return append([]ListSpec(nil), catalogue...) }

// Categories gives the categories in the order the window shows them.
func Categories() []string {
	return []string{CategorySecurity, CategoryAds, CategoryContent, CategoryGeography, CategoryCustom}
}

// IsCategory says whether c is one of Categories.
func IsCategory(c string) bool {
	for _, k := range Categories() {
		if k == c {
			return true
		}
	}
	return false
}

// ListIDs gives the ids of the built-in lists, in catalogue order.
func ListIDs() []string {
	out := make([]string, 0, len(catalogue))
	for _, l := range catalogue {
		out = append(out, l.ID)
	}
	return out
}

// builtin gives the catalogue entry of a built-in list id.
func builtin(id string) (ListSpec, bool) {
	for _, l := range catalogue {
		if l.ID == id {
			return l, true
		}
	}
	return ListSpec{}, false
}

// IsBuiltinID says whether id is a list of the catalogue.
func IsBuiltinID(id string) bool {
	_, ok := builtin(id)
	return ok
}

// GeographyList gives the catalogue entry of a geography list id.
func GeographyList(id string) (ListSpec, bool) {
	l, ok := builtin(id)
	return l, ok && l.Category == CategoryGeography
}

// DataListIDs gives the ids of the built-in lists that have a data file: every
// list of the catalogue but the geography lists, in catalogue order.
func DataListIDs() []string {
	out := make([]string, 0, len(catalogue))
	for _, l := range catalogue {
		if l.Category != CategoryGeography {
			out = append(out, l.ID)
		}
	}
	return out
}

// IsUserListID says whether id is the id of a person's own list: "u-" and 12
// lower-case hex characters.
func IsUserListID(id string) bool {
	if len(id) != 14 || id[:2] != "u-" {
		return false
	}
	for i := 2; i < len(id); i++ {
		c := id[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// ListOn says whether a list is on: the person's choice when the rule file
// holds one, else the catalogue default, else (a person's own list) true.
func (s State) ListOn(id string) bool {
	if on, ok := s.Lists[id]; ok {
		return on
	}
	if l, ok := builtin(id); ok {
		return l.Default
	}
	return true
}
