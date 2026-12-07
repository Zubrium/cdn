export function render(root) {
  root.textContent = 'Loading public catalog';
}

export async function hydrate(root, context, providers) {
  const items = await providers['qa-public-api'].getJSON(context.arguments.endpoint);
  if (context.signal.aborted) return;
  root.textContent = Array.isArray(items) ? String(items.length) + ' items' : 'Catalog unavailable';
}

export function update() {}
export function dispose() {}
