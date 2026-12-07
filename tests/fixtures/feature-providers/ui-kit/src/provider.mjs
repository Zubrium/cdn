export function createProvider() {
  return Object.freeze({
    mountButton({ signal }, root, { label }) {
      if (signal.aborted) return;
      const button = document.createElement('button');
      button.type = 'button';
      button.textContent = label;
      button.dataset.sharedUiKit = 'true';
      root.append(button);
    },
    hydrateButton({ signal }, root, onActivate) {
      if (signal.aborted) return;
      const button = root.querySelector('[data-shared-ui-kit="true"]');
      if (!button) throw new Error('shared_button_missing');
      button.addEventListener('click', onActivate, { signal });
    },
  });
}
