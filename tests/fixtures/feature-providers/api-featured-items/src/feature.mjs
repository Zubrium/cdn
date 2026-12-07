export function render(root) {
  root.textContent = 'Loading featured items';
}

export async function hydrate(root, context, providers) {
  const items = await providers['qa-public-api'].getJSON(context.arguments.endpoint);
  if (context.signal.aborted) return;
  root.textContent = Array.isArray(items) ? `${items.length} featured items` : 'Featured items unavailable';
}

export function update() {}
export function dispose() {}
