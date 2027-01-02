import { mkdtempSync, mkdirSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { generate } from '../../../scripts/openapi-types.ts';

let folder: string;
beforeEach(() => {
  folder = mkdtempSync(join(tmpdir(), 'openapi-types-'));
});
afterEach(() => rmSync(folder, { recursive: true }));

/** Writes the spec files and generates from `openapi.yaml`, without comments or extra whitespace. */
function types(files: Record<string, string>): string {
  for (const [name, text] of Object.entries(files)) {
    mkdirSync(dirname(join(folder, name)), { recursive: true });
    writeFileSync(join(folder, name), text);
  }
  return generate(join(folder, 'openapi.yaml'));
}
const compact = (text: string) => text.replace(/\/\*\*[\s\S]*?\*\/\s*/g, '').replace(/\s+/g, ' ');

/** The printed type of one schema named `T`. */
function schema(yaml: string, more = ''): string {
  const spec = `openapi: 3.1.0\npaths: {}\ncomponents:\n  schemas:\n    T: ${yaml}\n${more}`;
  return compact(types({ 'openapi.yaml': spec })).match(/schemas: \{ T: (.*?); (?:\w+: [^;]*; )*\}; responses:/)![1];
}

describe('schemas', () => {
  it.each([
    ['{ type: integer, format: int64 }', 'number'],
    ['{ type: [string, "null"] }', 'string | null'],
    ['{ type: string, enum: [a, b] }', '"a" | "b"'],
    ['{ type: [string, "null"], enum: [a, null] }', '"a" | null'],
    ['{ const: 1 }', '1'],
    ['{ type: array, items: { type: string } }', 'string[]'],
    ['{ type: array, items: { type: [string, "null"] } }', '(string | null)[]'],
    ['{ type: object }', 'Record<string, never>'],
    ['{ type: object, additionalProperties: true }', '{ [key: string]: unknown; }'],
    ['{ type: object, additionalProperties: { type: integer } }', '{ [key: string]: number; }'],
    ['{}', 'unknown']
  ])('prints %s as %s', (yaml, expected) => {
    expect(schema(yaml)).toBe(expected);
  });

  it('marks a property optional unless it is required or has a default', () => {
    expect(
      schema(`
      type: object
      required: [a]
      properties:
        a: { type: string }
        b: { type: string }
        c: { type: integer, default: 30 }
        d-e: { type: boolean }`)
    ).toBe('{ a: string; b?: string; c: number; "d-e"?: boolean; }');
  });

  it('parenthesizes a union inside an intersection and the reverse', () => {
    expect(schema('{ allOf: [{ enum: [a, b] }, { const: a }] }')).toBe('("a" | "b") & "a"');
    expect(
      schema('{ oneOf: [{ type: object, additionalProperties: true, properties: { a: { const: 1 } } }, { type: "null" }] }')
    ).toBe('({ a?: 1; } & { [key: string]: unknown; }) | null');
  });

  it('ignores branches that only say which properties are required', () => {
    expect(
      schema('{ type: object, properties: { a: { type: string } }, anyOf: [{ required: [a] }, {}] }')
    ).toBe('{ a?: string; }');
  });

  it('refers to a component by name, and prints a second name as an alias', () => {
    const text = compact(
      types({
        'openapi.yaml': `
openapi: 3.1.0
paths: {}
components:
  schemas:
    One: { $ref: "./schemas.yaml#/Shared" }
    Two: { $ref: "./schemas.yaml#/Shared" }
    User:
      type: object
      properties: { two: { $ref: "#/components/schemas/Two" }, own: { $ref: "./schemas.yaml#/Own" } }`,
        'schemas.yaml': 'Shared: { type: string }\nOwn: { type: integer }'
      })
    );
    expect(text).toContain('One: string; Two: components["schemas"]["One"];');
    expect(text).toContain('two?: components["schemas"]["One"]; own?: components["schemas"]["Own"];');
    expect(text).toContain('Own: number;');
  });
});

it('prints parameters, bodies and responses in the shape openapi-fetch reads', () => {
  const text = compact(
    types({
      'openapi.yaml': `
openapi: 3.1.0
paths:
  /things/{id}: { $ref: "./paths/thing.yaml" }
components:
  parameters:
    ID: { in: path, name: id, required: true, schema: { type: integer } }
  responses:
    Refused: { description: Refused }`,
      'paths/thing.yaml': `
parameters:
  - $ref: "../openapi.yaml#/components/parameters/ID"
put:
  operationId: saveThing
  x-read-only: false
  parameters:
    - { in: query, name: limit, schema: { type: integer, default: 5 } }
  requestBody:
    required: true
    content:
      application/json:
        schema: { type: object, properties: { mode: { type: string, default: auto } } }
  responses:
    '200':
      description: Saved
      headers: { ETag: { schema: { type: string } } }
      content: { application/json: { schema: { type: string } } }
    '409': { $ref: "../openapi.yaml#/components/responses/Refused" }`
    })
  );
  const parameters =
    'path: { id: components["parameters"]["ID"]; }; cookie?: never; }; ';
  expect(text).toContain(
    `"/things/{id}": { parameters: { query?: never; header?: never; ${parameters}` +
      'get?: never; put: operations["saveThing"]; post?: never;'
  );
  expect(text).toContain(
    `saveThing: { parameters: { query?: { limit?: number; }; header?: never; ${parameters}` +
      'requestBody: { content: { "application/json": { mode?: string; }; }; }; ' +
      'responses: { 200: { headers: { ETag?: string; [name: string]: unknown; }; ' +
      'content: { "application/json": string; }; }; 409: components["responses"]["Refused"]; }; };'
  );
  expect(text).toContain(
    'responses: { Refused: { headers: { [name: string]: unknown; }; content?: never; }; };'
  );
});

it('keeps descriptions as comments that cannot end early', () => {
  const text = types({
    'openapi.yaml':
      'openapi: 3.1.0\npaths: {}\ncomponents: { schemas: { T: { type: string, format: date, description: "a */ b" } } }'
  });
  expect(text).toContain('         * Format: date\n         * @description a *\\/ b\n         */\n        T: string;');
});

describe('stops on a spec it cannot print faithfully', () => {
  it.each([
    ['a keyword it does not know', '{ type: object, patternProperties: {} }', 'patternProperties'],
    ['text cut off by an unquoted comma', '{ type: string, description: Signed, as stored }', 'as stored'],
    ['a required property defined elsewhere', '{ allOf: [{ type: object }], required: [a] }', '"a" is not defined'],
    ['an unknown type', '{ type: text }', 'unsupported type "text"'],
    ['a reference to nothing', '{ $ref: "#/components/schemas/Gone" }', 'points at nothing'],
    ['a reference to itself', '{ $ref: "#/components/schemas/T" }', 'points at itself']
  ])('%s', (_, yaml, message) => {
    expect(() => schema(yaml)).toThrow(message);
  });

  it('two different components with one name', () => {
    expect(() =>
      types({
        'openapi.yaml':
          'openapi: 3.1.0\npaths: {}\ncomponents: { schemas: { T: { type: string }, U: { type: object, properties: { a: { $ref: "./other.yaml#/T" } } } } }',
        'other.yaml': 'T: { type: integer }'
      })
    ).toThrow('name "T" is empty or taken');
  });
});
