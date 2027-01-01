export async function render(root, context) {
  const library = await context.libraries.load('qa-ui-kit');
  library.mountButton(context, root, { label: context.arguments.label });
}
export async function hydrate(root, context) {
  const library = await context.libraries.load('qa-ui-kit');
  library.hydrateButton(context, root, () => { root.dataset.activatedBy = context.placementId; });
}
export async function update(root, context) {
  root.replaceChildren();
  await render(root, context);
}
export function dispose() {}
