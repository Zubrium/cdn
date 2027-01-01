package github

import "github.com/Zubrium/cdn/pkg/contracts"

const ComponentID = "worker.github"

type Descriptor struct{}

func (Descriptor) ComponentDescriptor() contracts.ComponentDescriptor {
	return contracts.ComponentDescriptor{ID: ComponentID, Kind: "worker", Version: 1}
}
