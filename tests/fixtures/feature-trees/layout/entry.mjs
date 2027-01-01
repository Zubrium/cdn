export function render(root) {
  const section = document.createElement('section');
  section.className = 'sample-section';
  const slot = document.createElement('template'); slot.dataset.featureSlot = 'items';
  section.append(slot); root.replaceChildren(section);
}
export function hydrate() {}
export function update() {}
export function dispose() {}
