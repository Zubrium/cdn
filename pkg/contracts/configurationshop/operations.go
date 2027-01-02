package configurationshop

import (
	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/pkg/contracts/shop"
)

type ConfigurationShopRead struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}
type ConfigurationShopResult struct {
	Source *shop.Source `json:"source,omitempty"`
	Policy *shop.Policy `json:"policy,omitempty"`
}
type ConfigurationShopSourceCreate struct {
	Input       shop.SourceInput `json:"input"`
	Enabled     bool             `json:"enabled"`
	OperationID string           `json:"operation_id"`
}
type ConfigurationShopSourceUpdate struct {
	ID       string `json:"id"`
	Revision int64  `json:"revision"`
	Interval int64  `json:"interval"`
	Enabled  bool   `json:"enabled"`
}
type ConfigurationShopPolicyCreate struct {
	Policy      shop.Policy `json:"policy"`
	OperationID string      `json:"operation_id"`
}
type ConfigurationShopPolicyUpdate struct {
	Policy   shop.Policy `json:"policy"`
	Revision int64       `json:"revision"`
}

func ConfigurationShopReadOperation() contracts.Operation[ConfigurationShopRead, ConfigurationShopResult] {
	return contracts.Operation[ConfigurationShopRead, ConfigurationShopResult]{Key: contracts.Key{ID: "configuration.shop.read", Version: 1}}
}
func ConfigurationShopSourceCreateOperation() contracts.Operation[ConfigurationShopSourceCreate, shop.Source] {
	return contracts.Operation[ConfigurationShopSourceCreate, shop.Source]{Key: contracts.Key{ID: "configuration.shop.source.create", Version: 1}}
}
func ConfigurationShopSourceUpdateOperation() contracts.Operation[ConfigurationShopSourceUpdate, shop.Source] {
	return contracts.Operation[ConfigurationShopSourceUpdate, shop.Source]{Key: contracts.Key{ID: "configuration.shop.source.update", Version: 1}}
}
func ConfigurationShopPolicyCreateOperation() contracts.Operation[ConfigurationShopPolicyCreate, shop.Policy] {
	return contracts.Operation[ConfigurationShopPolicyCreate, shop.Policy]{Key: contracts.Key{ID: "configuration.shop.policy.create", Version: 1}}
}
func ConfigurationShopPolicyUpdateOperation() contracts.Operation[ConfigurationShopPolicyUpdate, shop.Policy] {
	return contracts.Operation[ConfigurationShopPolicyUpdate, shop.Policy]{Key: contracts.Key{ID: "configuration.shop.policy.update", Version: 1}}
}
