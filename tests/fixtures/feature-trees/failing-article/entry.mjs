export async function render(root, context) {
  if (root) throw new Error('Deliberate acceptance render failure');
  const { makeButton } = await context.libraries.load('sample-button');
  const article = document.createElement('article');
  const title = document.createElement('h2'); title.textContent = context.arguments.title || 'Статья';
  const body = document.createElement('p'); body.textContent = context.arguments.body || 'Пример текста';
  article.append(title, body, makeButton({ label: 'К списку', href: '/' }));
  root.replaceChildren(article);
}
export function hydrate() {}
export async function update(root, context) { await render(root, context); }
export function dispose() {}
