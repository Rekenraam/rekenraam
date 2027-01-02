/**
 * Generates `src/lib/api/schema.d.ts` from the OpenAPI spec.
 *
 * It covers the part of OpenAPI 3.1 that `api/openapi` uses and stops on
 * anything else: a keyword missing from the lists below could change a type, so
 * it must be handled or listed on purpose. The output has the shape that
 * `openapi-fetch` expects (`paths`, `components`, `operations`).
 */
import { readFileSync, writeFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { JSON_SCHEMA, load } from 'js-yaml';

type Node = Record<string, any>;
type Target = { file: string; pointer: string; node: Node };
type Kind = 'schemas' | 'responses' | 'parameters' | 'headers';

const METHODS = ['get', 'put', 'post', 'delete', 'options', 'head', 'patch', 'trace'];
const PARAMETER_PLACES = ['query', 'header', 'path', 'cookie'];
const PRIMITIVES: Record<string, string> = {
  string: 'string',
  integer: 'number',
  number: 'number',
  boolean: 'boolean',
  null: 'null'
};

const words = (text: string) => new Set(text.split(/\s+/));
// Keywords that only document or validate a value are allowed but print no type.
// `x-` extensions are allowed everywhere.
const KEYWORDS = {
  root: words('openapi info servers paths components security tags'),
  components: words('schemas responses parameters headers securitySchemes'),
  path: words(`parameters summary description ${METHODS.join(' ')}`),
  operation: words(
    'operationId summary description tags security deprecated parameters requestBody responses'
  ),
  parameter: words('name in required description deprecated schema example style explode'),
  requestBody: words('description required content'),
  response: words('description headers content'),
  header: words('description required deprecated schema example'),
  media: words('schema example examples encoding'),
  schema: words(
    `type format title description deprecated default example examples readOnly writeOnly
     properties required additionalProperties items enum const oneOf anyOf allOf
     minimum maximum exclusiveMinimum exclusiveMaximum multipleOf minLength maxLength pattern
     minItems maxItems uniqueItems minProperties maxProperties`
  ),
  ref: words('$ref description')
};

const list = (value: unknown): any[] =>
  value === undefined ? [] : Array.isArray(value) ? value : [value];
const key = (name: string) => (/^(\d+|[A-Za-z_$][\w$]*)$/.test(name) ? name : JSON.stringify(name));
const block = (rows: string[]) => `{\n${rows.join('\n').replace(/^(?=.)/gm, '    ')}\n}`;

/** A printed type. `op` is its outermost operator, so that a parent can add parentheses. */
type Printed = { text: string; op?: '|' | '&' };
const UNKNOWN: Printed = { text: 'unknown' };

function join(op: '|' | '&', parts: Printed[]): Printed {
  // `unknown` adds nothing to an intersection, and makes a whole union unknown.
  const unknown = parts.some((part) => part === UNKNOWN);
  if (op === '|' && unknown) return UNKNOWN;
  const kept = op === '&' ? parts.filter((part) => part !== UNKNOWN) : parts;
  const unique = kept.filter((part, i) => kept.findIndex((other) => other.text === part.text) === i);
  if (unique.length < 2) return unique[0] ?? UNKNOWN;
  return {
    op,
    text: unique.map((part) => (part.op && part.op !== op ? `(${part.text})` : part.text)).join(` ${op} `)
  };
}

function comment(node: Node): string {
  const text = (value: unknown) =>
    (typeof value === 'object' ? JSON.stringify(value, null, 2) : String(value))
      .trimEnd()
      .replace(/\r?\n/g, '\n *     ')
      .replace(/ +$/gm, '')
      .replaceAll('*/', '*\\/');
  const example = node.example ?? list(node.examples)[0];
  const lines = [
    ...[node.title, node.summary].filter(Boolean).map(text),
    ...(node.format ? [`Format: ${node.format}`] : []),
    ...(node.deprecated ? ['@deprecated'] : []),
    ...(node.description ? [`@description ${text(node.description)}`] : []),
    ...(node.default !== undefined ? [`@default ${text(node.default)}`] : []),
    ...(example !== undefined ? [`@example ${text(example)}`] : []),
    ...('const' in node ? ['@constant'] : []),
    ...(node.enum ? [`@enum {${list(node.type).join('|') || 'unknown'}}`] : [])
  ];
  if (lines.length === 0) return '';
  return lines.length === 1 && !lines[0].includes('\n')
    ? `/** ${lines[0]} */\n`
    : `/**\n * ${lines.join('\n * ')}\n */\n`;
}

/** Returns the declaration file for the OpenAPI document at `root`. */
export function generate(root: string): string {
  const documents = new Map<string, Node>();
  const names: Record<Kind, Map<string, string>> = {
    schemas: new Map(),
    responses: new Map(),
    parameters: new Map(),
    headers: new Map()
  };
  const queue: { kind: Kind; name: string; target: Target }[] = [];
  const operations = new Map<string, string>();

  function read(file: string): Node {
    let document = documents.get(file);
    if (!document) {
      document = load(readFileSync(file, 'utf8'), { schema: JSON_SCHEMA, filename: file }) as Node;
      documents.set(file, document);
    }
    return document;
  }

  function allow(node: Node, what: keyof typeof KEYWORDS, file: string) {
    if (node === null || typeof node !== 'object' || Array.isArray(node)) {
      throw new Error(`${file}: expected a ${what} object, found ${JSON.stringify(node)}`);
    }
    for (const word of Object.keys(node)) {
      if (!KEYWORDS[what].has(word) && !word.startsWith('x-')) {
        throw new Error(`${file}: unsupported ${what} keyword ${JSON.stringify(word)}`);
      }
    }
  }

  function follow(file: string, node: Node): Target {
    let target: Target = { file, pointer: '', node };
    const seen = new Set<string>();
    while (target.node.$ref !== undefined) {
      const ref: string = target.node.$ref;
      allow(target.node, 'ref', target.file);
      const [path, pointer = ''] = ref.split('#');
      const next = path ? resolve(dirname(target.file), path) : target.file;
      const found = pointer
        .split('/')
        .slice(1)
        .reduce<any>((at, part) => at?.[part.replaceAll('~1', '/').replaceAll('~0', '~')], read(next));
      if (!found || typeof found !== 'object') {
        throw new Error(`${target.file}: $ref ${JSON.stringify(ref)} points at nothing`);
      }
      if (seen.has(next + '#' + pointer)) {
        throw new Error(`${target.file}: $ref ${JSON.stringify(ref)} points at itself`);
      }
      seen.add(next + '#' + pointer);
      target = { file: next, pointer, node: found };
    }
    return target;
  }

  const id = (target: Target) => `${target.file}#${target.pointer}`;

  /** The type's reference. A target that the root document does not register is named here. */
  function component(kind: Kind, target: Target): Printed {
    if (!names[kind].has(id(target))) register(kind, target.pointer.split('/').pop()!, target);
    return { text: `components["${kind}"][${JSON.stringify(names[kind].get(id(target)))}]` };
  }

  function register(kind: Kind, name: string, target: Target) {
    if (!name || queue.some((entry) => entry.kind === kind && entry.name === name)) {
      throw new Error(`${id(target)}: ${kind} name "${name}" is empty or taken`);
    }
    // Two names for one target: the first is printed in full, the second refers to it.
    if (!names[kind].has(id(target))) names[kind].set(id(target), name);
    queue.push({ kind, name, target });
  }

  // `request` marks a type written inside a request: a property with a default
  // may be left out there, while a response always carries it.
  function schema(node: Node | boolean | undefined, file: string, request = false): Printed {
    if (node === undefined || node === true) return UNKNOWN;
    if (node === false) return { text: 'never' };
    if (node?.$ref !== undefined) return component('schemas', follow(file, node));
    allow(node, 'schema', file);
    if ('const' in node) return { text: JSON.stringify(node.const) };

    const nested = (nodes: Node[]) => nodes.map((each) => schema(each, file, request));
    const types = list(node.type);
    if (node.enum) {
      const values = node.enum.map((value: unknown) => ({ text: JSON.stringify(value) }));
      return join('|', values);
    }
    // A branch with nothing but `required` constrains the value and has no type of its own.
    const undefinedName = list(node.required).find((name) => !(name in (node.properties ?? {})));
    if (undefinedName && Object.keys(node).length > 1) {
      throw new Error(`${file}: required property ${JSON.stringify(undefinedName)} is not defined beside it`);
    }
    const combined = [
      ...(node.allOf ? nested(node.allOf) : []),
      ...[node.oneOf, node.anyOf].filter(Boolean).map((nodes) => join('|', nested(nodes)))
    ];
    if (types.length === 0 && (node.properties || node.additionalProperties !== undefined)) {
      types.push('object');
    }
    const own = types.map((type): Printed => {
      if (type === 'object') return object(node, file, request, combined.length > 0);
      if (type === 'array') {
        const item = schema(node.items, file, request);
        return { text: `${item.op ? `(${item.text})` : item.text}[]` };
      }
      if (!PRIMITIVES[type]) throw new Error(`${file}: unsupported type ${JSON.stringify(type)}`);
      return { text: PRIMITIVES[type] };
    });
    return join('&', [...(own.length ? [join('|', own)] : []), ...combined]);
  }

  function object(node: Node, file: string, request: boolean, combined: boolean): Printed {
    const properties = Object.entries<Node>(node.properties ?? {});
    const required = new Set(node.required);
    const rest = node.additionalProperties
      ? { text: block([`[key: string]: ${schema(node.additionalProperties, file, request).text};`]) }
      : undefined;
    if (properties.length === 0) {
      return rest ?? (combined ? UNKNOWN : { text: 'Record<string, never>' });
    }
    const rows = properties.map(([name, property]) => {
      const always = required.has(name) || (!request && property.default !== undefined);
      return `${comment(property)}${key(name)}${always ? '' : '?'}: ${schema(property, file, request).text};`;
    });
    return join('&', [{ text: block(rows) }, ...(rest ? [rest] : [])]);
  }

  function content(node: Node, file: string, request = false): string {
    return block(
      Object.entries<Node>(node).map(([type, media]) => {
        allow(media, 'media', file);
        return `${comment(media)}${JSON.stringify(type)}: ${schema(media.schema, file, request).text};`;
      })
    );
  }

  function response(node: Node, file: string): string {
    if (node.$ref !== undefined) return component('responses', follow(file, node)).text;
    allow(node, 'response', file);
    const headers = Object.entries<Node>(node.headers ?? {}).map(([name, header]) => {
      // A shared header is one that the server sends every time.
      if (header.$ref !== undefined) {
        return `${key(name)}: ${component('headers', follow(file, header)).text};`;
      }
      allow(header, 'header', file);
      const optional = header.required ? '' : '?';
      return `${comment(header)}${key(name)}${optional}: ${schema(header.schema, file).text};`;
    });
    return block([
      `headers: ${block([...headers, '[name: string]: unknown;'])};`,
      node.content ? `content: ${content(node.content, file)};` : 'content?: never;'
    ]);
  }

  function parameters(nodes: Node[], file: string): string {
    const resolved = nodes.map((node) => ({ node, target: follow(file, node) }));
    for (const { target } of resolved) {
      allow(target.node, 'parameter', target.file);
      if (!PARAMETER_PLACES.includes(target.node.in)) {
        throw new Error(`${target.file}: unsupported parameter place ${JSON.stringify(target.node.in)}`);
      }
    }
    return block(
      PARAMETER_PLACES.map((place) => {
        const here = resolved.filter(({ target }) => target.node.in === place);
        if (here.length === 0) return `${place}?: never;`;
        const rows = here.map(({ node, target }) => {
          const type = node.$ref
            ? component('parameters', target)
            : schema(target.node.schema, target.file, true);
          const optional = target.node.required ? '' : '?';
          return `${comment(target.node)}${key(target.node.name)}${optional}: ${type.text};`;
        });
        const optional = here.some(({ target }) => target.node.required) ? '' : '?';
        return `${place}${optional}: ${block(rows)};`;
      })
    );
  }

  function operation(node: Node, file: string, shared: Node[]): string {
    allow(node, 'operation', file);
    const rows = [`parameters: ${parameters([...shared, ...(node.parameters ?? [])], file)};`];
    const body = node.requestBody;
    if (body) {
      allow(body, 'requestBody', file);
      const type = block([`content: ${content(body.content, file, true)};`]);
      rows.push(`${comment(body)}requestBody${body.required ? '' : '?'}: ${type};`);
    } else {
      rows.push('requestBody?: never;');
    }
    const responses = Object.entries<Node>(node.responses).map(([status, each]) => {
      return `${comment(each)}${key(status)}: ${response(each, file)};`;
    });
    rows.push(`responses: ${block(responses)};`);
    if (!node.operationId) return block(rows);
    if (operations.has(node.operationId)) {
      throw new Error(`${file}: operationId ${JSON.stringify(node.operationId)} is used twice`);
    }
    operations.set(node.operationId, block(rows));
    return `operations[${JSON.stringify(node.operationId)}]`;
  }

  const spec = read(root);
  allow(spec, 'root', root);
  allow(spec.components ?? {}, 'components', root);

  for (const kind of Object.keys(names) as Kind[]) {
    for (const [name, node] of Object.entries<Node>(spec.components?.[kind] ?? {})) {
      const target = node.$ref
        ? follow(root, node)
        : { file: root, pointer: `/components/${kind}/${name}`, node };
      register(kind, name, target);
    }
  }

  const paths = Object.entries<Node>(spec.paths).map(([path, node]) => {
    const target = follow(root, node);
    allow(target.node, 'path', target.file);
    const shared = target.node.parameters ?? [];
    const methods = METHODS.map((method) => {
      const each = target.node[method];
      if (!each) return `${method}?: never;`;
      return `${comment(each)}${method}: ${operation(each, target.file, shared)};`;
    });
    return `${JSON.stringify(path)}: ${block([
      `parameters: ${parameters(shared, target.file)};`,
      ...methods
    ])};`;
  });

  // Printing a component can register another one, so the queue grows as it is read.
  const printed: Record<Kind, string[]> = { schemas: [], responses: [], parameters: [], headers: [] };
  for (const { kind, name, target } of queue) {
    const { file, node } = target;
    let type: string;
    if (names[kind].get(id(target)) !== name) {
      printed[kind].push(`${key(name)}: ${component(kind, target).text};`);
      continue;
    }
    if (kind === 'responses') {
      type = response(node, file);
    } else if (kind === 'schemas') {
      type = schema(node, file).text;
    } else {
      allow(node, kind === 'headers' ? 'header' : 'parameter', file);
      type = schema(node.schema, file, kind === 'parameters').text;
    }
    printed[kind].push(`${comment(node)}${key(name)}: ${type};`);
  }

  const section = (kind: Kind) =>
    `${kind}: ${printed[kind].length ? block(printed[kind]) : 'never'};`;
  const operationRows = [...operations].map(([name, type]) => `${key(name)}: ${type};`);
  return `/**
 * Generated from api/openapi by frontend/scripts/openapi-types.ts. Do not edit:
 * change the spec and run \`pnpm --dir frontend run openapi:generate\`.
 */

export interface paths ${block(paths)}
export type webhooks = Record<string, never>;
export interface components ${block([
    section('schemas'),
    section('responses'),
    section('parameters'),
    'requestBodies: never;',
    section('headers'),
    'pathItems: never;'
  ])}
export type $defs = Record<string, never>;
export interface operations ${block(operationRows)}
`;
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const from = (path: string) => fileURLToPath(new URL(path, import.meta.url));
  writeFileSync(from('../src/lib/api/schema.d.ts'), generate(from('../../api/openapi/openapi.yaml')));
}
