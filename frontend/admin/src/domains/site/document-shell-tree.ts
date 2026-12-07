import type { SiteDocumentShellBodyNode } from "@/types";

export function moveItem<T>(items: readonly T[], index: number, delta: -1 | 1): T[] {
  if (!Number.isInteger(index) || index < 0 || index >= items.length) return [...items];
  const destination = index + delta;
  if (destination < 0 || destination >= items.length) return [...items];
  const next = [...items];
  [next[index], next[destination]] = [next[destination], next[index]];
  return next;
}

export function replaceBodyNode(
  nodes: readonly SiteDocumentShellBodyNode[],
  path: readonly number[],
  replacement: SiteDocumentShellBodyNode,
): SiteDocumentShellBodyNode[] {
  if (path.length === 0) return [...nodes];
  const [index, ...rest] = path;
  if (index < 0 || index >= nodes.length) return [...nodes];
  const next = [...nodes];
  if (rest.length === 0) {
    next[index] = replacement;
    return next;
  }
  const target = nodes[index];
  if (target.kind !== "element") return next;
  next[index] = { ...target, children: replaceBodyNode(target.children ?? [], rest, replacement) };
  return next;
}

export function removeBodyNode(
  nodes: readonly SiteDocumentShellBodyNode[],
  path: readonly number[],
): SiteDocumentShellBodyNode[] {
  if (path.length === 0) return [...nodes];
  const [index, ...rest] = path;
  if (index < 0 || index >= nodes.length) return [...nodes];
  if (rest.length === 0) return nodes.filter((_, itemIndex) => itemIndex !== index);
  const target = nodes[index];
  if (target.kind !== "element") return [...nodes];
  const next = [...nodes];
  next[index] = { ...target, children: removeBodyNode(target.children ?? [], rest) };
  return next;
}

export function appendBodyNode(
  nodes: readonly SiteDocumentShellBodyNode[],
  parentPath: readonly number[] | null,
  value: SiteDocumentShellBodyNode,
): SiteDocumentShellBodyNode[] {
  if (!parentPath || parentPath.length === 0) return [...nodes, value];
  const [index, ...rest] = parentPath;
  const target = nodes[index];
  if (!target || target.kind !== "element") return [...nodes];
  const next = [...nodes];
  if (rest.length === 0) {
    next[index] = { ...target, children: [...(target.children ?? []), value] };
    return next;
  }
  next[index] = { ...target, children: appendBodyNode(target.children ?? [], rest, value) };
  return next;
}
