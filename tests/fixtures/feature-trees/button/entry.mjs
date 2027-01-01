export function makeButton({ label = 'Подробнее', href = '/' } = {}) {
  const link = document.createElement('a');
  link.className = 'sample-button'; link.textContent = label;
  if (typeof href === 'string' && href.startsWith('/') && !href.startsWith('//')) link.setAttribute('href', href);
  return link;
}
export function render(root, context) { root.replaceChildren(makeButton(context.arguments)); }
export function hydrate() {}
export function update(root, context) { render(root, context); }
export function dispose() {}
