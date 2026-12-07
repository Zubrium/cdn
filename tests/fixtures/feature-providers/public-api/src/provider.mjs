export function createProvider({ publicFetch }) {
  return Object.freeze({
    async getJSON({ signal }, url) {
      const response = await publicFetch(url, {
        method: 'GET',
        headers: { accept: 'application/json' },
        signal,
      });
      if (!response.ok) throw new Error('public_api_unavailable');
      return response.json();
    },
  });
}
