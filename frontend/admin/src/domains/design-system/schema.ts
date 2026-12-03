import { z } from "zod";

const label = z.string().refine((value) => value.trim() && Array.from(value).length <= 160);
const id = z.string().uuid();
const kind = z.enum(["color", "length", "number", "font", "shadow"]);
const color = z.object({
  hex: z.string().regex(/^#[0-9a-f]{6}$/i),
  opacity: z.number().finite().min(0).max(100),
}).strict();
const value = z.object({
  number: z.number().finite().optional(),
  unit: z.enum(["px", "rem", "em", "%", "vw", "vh", "svh", "ch"]).optional(),
  color: color.optional(),
  font: z.string().min(1).optional(),
  shadow: z.object({
    x: z.number().finite(),
    y: z.number().finite(),
    blur: z.number().finite().nonnegative(),
    spread: z.number().finite(),
    color,
    inset: z.boolean(),
  }).strict().optional(),
  baseTokenId: id.optional(),
}).strict();
const values = z.record(z.string(), value);

export const themeSchema = z.object({
  formatVersion: z.literal(2),
  groups: z.array(z.object({ id, name: label }).strict()),
  baseTokens: z.array(z.object({ id, name: label, groupId: id, kind, value }).strict()),
  featureValues: values,
  breakpoints: z.array(z.object({
    id, name: label, minWidthPx: z.number().int().safe().nonnegative(),
    baseValues: values, featureValues: values,
  }).strict()),
  fonts: z.array(z.object({
    family: z.string().min(1), mediaId: id, weight: z.string().min(1),
    style: z.enum(["normal", "italic"]), unicodeRange: z.string().optional(),
  }).strict()),
  brandLogoMediaId: id.optional(),
}).strict();

export const designWorkspaceSchema = z.object({
  snapshot: z.unknown(),
  designSystem: themeSchema,
  featureTokens: z.array(z.object({
    featureKey: z.string().min(1),
    featureName: z.string().min(1),
    definition: z.object({
      key: z.string().regex(/^[a-z][a-z0-9-]{0,79}$/), label, group: label, kind, default: value,
    }).strict(),
  }).strict()),
}).strict();
