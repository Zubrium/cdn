import { describe, expect, it } from "vitest";
import { documentShellSchema } from "../../../../../../frontend/admin/src/domains/site/document-shell-schema";
import { moveItem, removeBodyNode, replaceBodyNode } from "../../../../../../frontend/admin/src/domains/site/document-shell-tree";
import type { SiteDocumentShell, SiteDocumentShellBodyNode } from "@/types";

const standardShell: SiteDocumentShell = {
  format_version: 1,
  head: [{ kind: "seo" }],
  body: [
    { kind: "element", tag: "main", children: [{ kind: "main_placements" }] },
    { kind: "outside_placements" },
  ],
};

describe("document shell runtime schema", () => {
  it("accepts the standard shell tree", () => {
    expect(documentShellSchema.safeParse(standardShell).success).toBe(true);
  });

  it("rejects changes that remove or duplicate the system insertion markers", () => {
    expect(documentShellSchema.safeParse({ ...standardShell, head: [] }).success).toBe(false);
    expect(documentShellSchema.safeParse({ ...standardShell, head: [{ kind: "seo" }, { kind: "seo" }] }).success).toBe(false);
    expect(documentShellSchema.safeParse({ ...standardShell, body: [{ kind: "element", tag: "main", children: [] }, { kind: "outside_placements" }] }).success).toBe(false);
  });

  it("rejects executable or system-owned HTML attributes", () => {
    const unsafe: SiteDocumentShell = {
      ...standardShell,
      body: [{ kind: "element", tag: "a", attributes: { href: "javascript:alert(1)", onclick: "run()" } }, ...standardShell.body],
    };
    expect(documentShellSchema.safeParse(unsafe).success).toBe(false);
    expect(documentShellSchema.safeParse({ ...standardShell, head: [{ kind: "meta", name: "viewport", content: "width=device-width" }] }).success).toBe(false);
  });

  it("rejects control characters in text and metadata values", () => {
    const invalid: SiteDocumentShell = {
      ...standardShell,
      head: [...standardShell.head, { kind: "meta", name: "theme-color", content: "#ffffff\u0001" }],
      body: [...standardShell.body, { kind: "text", text: "bad\u0001text" }],
    };
    expect(documentShellSchema.safeParse(invalid).success).toBe(false);
  });
});

describe("document shell tree editing", () => {
  it("reorders a list without mutating its input and keeps boundaries stable", () => {
    const values = ["first", "second", "third"];
    expect(moveItem(values, 1, -1)).toEqual(["second", "first", "third"]);
    expect(moveItem(values, 0, -1)).toEqual(values);
    expect(values).toEqual(["first", "second", "third"]);
  });

  it("replaces and removes a node by a stable tree path", () => {
    const tree: SiteDocumentShellBodyNode[] = [
      { kind: "element", tag: "div", children: [{ kind: "text", text: "old" }, { kind: "text", text: "keep" }] },
      { kind: "outside_placements" },
    ];
    expect(replaceBodyNode(tree, [0, 0], { kind: "text", text: "new" })[0]).toEqual({
      kind: "element", tag: "div", children: [{ kind: "text", text: "new" }, { kind: "text", text: "keep" }],
    });
    expect(removeBodyNode(tree, [0, 0])[0]).toEqual({ kind: "element", tag: "div", children: [{ kind: "text", text: "keep" }] });
    expect(tree[0]).toEqual({ kind: "element", tag: "div", children: [{ kind: "text", text: "old" }, { kind: "text", text: "keep" }] });
  });
});
