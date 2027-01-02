package contracts

// These operations are bound to a private configuration dispatcher. The
// configured service identity is held by its composition, outside payloads.
type ConfigurationRouteID struct {
	ID string `json:"id"`
}
type ConfigurationRouteList struct {
	Cursor string `json:"cursor"`
	Limit  int    `json:"limit"`
}
type ConfigurationRouteCreate struct {
	Path        string      `json:"path"`
	Match       string      `json:"match"`
	Target      RouteTarget `json:"target"`
	OperationID string      `json:"operation_id"`
}
type ConfigurationRouteUpdate struct {
	ID       string      `json:"id"`
	Revision int64       `json:"revision"`
	Target   RouteTarget `json:"target"`
}

func ConfigurationRouteGetOperation() Operation[ConfigurationRouteID, Route] {
	return Operation[ConfigurationRouteID, Route]{Key: Key{ID: "configuration.router.get", Version: 1}}
}
func ConfigurationRouteListOperation() Operation[ConfigurationRouteList, RoutePage] {
	return Operation[ConfigurationRouteList, RoutePage]{Key: Key{ID: "configuration.router.list", Version: 1}}
}
func ConfigurationRouteCreateOperation() Operation[ConfigurationRouteCreate, Route] {
	return Operation[ConfigurationRouteCreate, Route]{Key: Key{ID: "configuration.router.create", Version: 1}}
}
func ConfigurationRouteUpdateOperation() Operation[ConfigurationRouteUpdate, Route] {
	return Operation[ConfigurationRouteUpdate, Route]{Key: Key{ID: "configuration.router.update", Version: 1}}
}
