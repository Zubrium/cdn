export async function render(root, context) {
  const { makeButton } = await context.libraries.load('sample-button');
  const panel = document.createElement('aside');
  panel.append(makeButton({ label: 'На главную', href: '/' }));
  root.replaceChildren(panel);
}
export function hydrate() {}
export async function update(root, context) { await render(root, context); }
export function dispose() {}
