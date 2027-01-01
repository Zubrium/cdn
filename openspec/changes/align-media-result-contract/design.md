## Design

The worker and Website use the same versioned WorkResult contract. Website first checks the scoped task identity and result size, then validates the shared contract and compares its output name, profile, processor and input fingerprint with the persisted job. Core file metadata is verified before publication. Invalid results remain unpublished.
