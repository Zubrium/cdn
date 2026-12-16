function element(tag, text) {
  const node = document.createElement(tag);
  if (text !== undefined) node.textContent = text;
  return node;
}
export function render(root, context) {
  const head = element('head');
  const charset = element('meta'); charset.setAttribute('charset', 'utf-8'); head.append(charset);
  head.append(element('title', context.document.title));
  for (const [name, content] of [['description', context.document.description], ['robots', context.document.robots]]) {
    if (!content) continue;
    const meta = element('meta'); meta.name = name; meta.content = content; head.append(meta);
  }
  for (const [name, content] of Object.entries(context.document.og_metadata ?? {})) {
    const meta = element('meta'); meta.setAttribute('property', 'og:' + name); meta.content = content; head.append(meta);
  }
  const body = element('body');
  const main = element('main');
  const slot = element('template'); slot.dataset.featureSlot = 'content'; main.append(slot);
  body.append(main); root.lang = context.locale; root.replaceChildren(head, body);
}
export function hydrate() {}
export function update() {}
export function dispose() {}
