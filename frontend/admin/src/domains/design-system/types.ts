import type { DesignFont, SiteSnapshot } from "@/types";

export type TokenKind = "color" | "length" | "number" | "font" | "shadow";
export interface TokenColor { hex: string; opacity: number }
export interface TokenShadow { x: number; y: number; blur: number; spread: number; color: TokenColor; inset: boolean }
export interface TokenValue { number?: number; unit?: string; color?: TokenColor; font?: string; shadow?: TokenShadow; baseTokenId?: string }
export interface TokenGroup { id: string; name: string }
export interface BaseToken { id: string; name: string; groupId: string; kind: TokenKind; value: TokenValue }
export interface FeatureTokenDefinition { key: string; label: string; group: string; kind: TokenKind; default: TokenValue }
export interface SnapshotFeatureToken { featureKey: string; featureName: string; definition: FeatureTokenDefinition }
export interface TokenBreakpoint { id: string; name: string; minWidthPx: number; baseValues: Record<string, TokenValue>; featureValues: Record<string, TokenValue> }
export interface StructuredDesignSystem {
  formatVersion: 2;
  groups: TokenGroup[];
  baseTokens: BaseToken[];
  featureValues: Record<string, TokenValue>;
  breakpoints: TokenBreakpoint[];
  fonts: DesignFont[];
  brandLogoMediaId?: string;
}
export interface SnapshotDesignWorkspace { snapshot: SiteSnapshot; designSystem: StructuredDesignSystem; featureTokens: SnapshotFeatureToken[] }
export function initialTokenValue(kind: TokenKind): TokenValue {
  switch (kind) {
    case "color": return { color: { hex: "#000000", opacity: 100 } };
    case "length": return { number: 0, unit: "px" };
    case "number": return { number: 0 };
    case "font": return { font: "system-ui" };
    case "shadow": return { shadow: { x: 0, y: 0, blur: 0, spread: 0, color: { hex: "#000000", opacity: 20 }, inset: false } };
  }
}

export function effectiveBaseValue(theme: StructuredDesignSystem, token: BaseToken, breakpointId: string): TokenValue {
  let value = token.value;
  const selected = theme.breakpoints.find((bp) => bp.id === breakpointId);
  if (!selected) return value;
  for (const bp of [...theme.breakpoints].sort((a, b) => a.minWidthPx - b.minWidthPx)) {
    if (bp.minWidthPx <= selected.minWidthPx && bp.baseValues[token.id]) value = bp.baseValues[token.id]!;
  }
  return value;
}
export function effectiveFeatureValue(theme: StructuredDesignSystem, token: SnapshotFeatureToken, breakpointId: string): TokenValue {
  const key = `${token.featureKey}/${token.definition.key}`;
  let value = theme.featureValues[key] ?? token.definition.default;
  const selected = theme.breakpoints.find((bp) => bp.id === breakpointId);
  if (!selected) return value;
  for (const bp of [...theme.breakpoints].sort((a, b) => a.minWidthPx - b.minWidthPx)) {
    if (bp.minWidthPx <= selected.minWidthPx && bp.featureValues[key]) value = bp.featureValues[key]!;
  }
  return value;
}

/**
 * Prepares a design for a new snapshot using only the tokens declared by its
 * pinned features. Legacy base-token links are materialized as literals at
 * each width where their effective value changes; the source snapshot stays
 * untouched.
 */
export function featureOwnedDesign(theme: StructuredDesignSystem, tokens: SnapshotFeatureToken[]): StructuredDesignSystem {
  const tokenByKey = new Map(tokens.map((token) => [`${token.featureKey}/${token.definition.key}`, token]));
  const resolvedValue = (token: SnapshotFeatureToken, breakpointId: string): TokenValue | undefined => {
    const value = effectiveFeatureValue(theme, token, breakpointId);
    if (!value.baseTokenId) return value;
    const base = theme.baseTokens.find((item) => item.id === value.baseTokenId);
    return base ? effectiveBaseValue(theme, base, breakpointId) : undefined;
  };
  const breakpoints = [...theme.breakpoints].sort((a, b) => a.minWidthPx - b.minWidthPx);
  const featureValues: Record<string, TokenValue> = {};
  for (const [key] of Object.entries(theme.featureValues)) {
    const token = tokenByKey.get(key);
    const value = token && resolvedValue(token, "");
    if (value) featureValues[key] = value;
  }
  const breakpointValues = new Map<string, Record<string, TokenValue>>(
    theme.breakpoints.map((breakpoint) => [breakpoint.id, {}]),
  );
  for (const breakpoint of theme.breakpoints) {
    for (const [key] of Object.entries(breakpoint.featureValues)) {
      const token = tokenByKey.get(key);
      const value = token && resolvedValue(token, breakpoint.id);
      if (value) breakpointValues.get(breakpoint.id)![key] = value;
    }
  }

  for (const token of tokens) {
    const key = `${token.featureKey}/${token.definition.key}`;
    const rootOverride = theme.featureValues[key];
    const rootValue = rootOverride ? resolvedValue(token, "") : undefined;
    let inherited = rootValue ?? token.definition.default;
    for (const breakpoint of breakpoints) {
      const value = resolvedValue(token, breakpoint.id);
      if (value && JSON.stringify(value) !== JSON.stringify(inherited)) {
        breakpointValues.get(breakpoint.id)![key] = value;
      }
      if (value) inherited = value;
    }
  }

  return {
    ...theme,
    groups: [],
    baseTokens: [],
    featureValues,
    breakpoints: theme.breakpoints.flatMap((breakpoint) => {
      const featureValues = breakpointValues.get(breakpoint.id) ?? {};
      return Object.keys(featureValues).length > 0 ? [{ ...breakpoint, baseValues: {}, featureValues }] : [];
    }),
  };
}
