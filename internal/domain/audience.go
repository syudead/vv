package domain

// Audience is a viewer's role. The zero value is a guest, so omitted values fail closed.
type Audience struct {
	owner bool
}

var (
	AudienceGuest = Audience{}
	AudienceOwner = Audience{owner: true}
)

func (a Audience) IsOwner() bool { return a.owner }

// String returns the owner/guest names used by X-VV-Audience.
func (a Audience) String() string {
	if a.IsOwner() {
		return "owner"
	}
	return "guest"
}
