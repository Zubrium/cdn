export function render(root, context, providers) {
  providers['qa-ui-kit'].mountButton(root, { label: context.arguments.label });
}

export function hydrate(root, context, providers) {
  providers['qa-ui-kit'].hydrateButton(root, () => {
    root.dataset.activatedBy = context.placementId;
  });
}

export function update(root, context, providers) {
  providers['qa-ui-kit'].mountButton(root, { label: context.arguments.label });
}

export function dispose() {}
