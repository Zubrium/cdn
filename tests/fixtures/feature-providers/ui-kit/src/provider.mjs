const instanceID = 'qa-ui-kit-' + (globalThis.__qaUIKitLoads = (globalThis.__qaUIKitLoads ?? 0) + 1);
export function mountButton({ signal }, root, { label }) {
  if (signal.aborted) return;
  const button = document.createElement('button');
  button.type = 'button';
  button.textContent = label;
  button.dataset.sharedUiKit = 'true';
  button.dataset.sharedUiKitInstance = instanceID;
  root.append(button);
}
export function hydrateButton({ signal }, root, onActivate) {
  if (signal.aborted) return;
  const button = root.querySelector('[data-shared-ui-kit="true"]');
  if (!button) throw new Error('shared_button_missing');
  button.dataset.sharedUiKitHydrated = instanceID;
  button.addEventListener('click', onActivate, { signal });
}
