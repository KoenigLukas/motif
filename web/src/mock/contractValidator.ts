import Ajv2020, { type AnySchemaObject, type ErrorObject, type ValidateFunction } from 'ajv/dist/2020';
import addFormats from 'ajv-formats';
import YAML from 'yaml';
import defaultAppApiYaml from '../../../contracts/openapi/app-api.yaml?raw';
import defaultCommonYaml from '../../../contracts/openapi/common.yaml?raw';
import { isPlainRecord } from './routes/common';

type JsonRecord = Record<string, unknown>;
type DocName = 'app-api' | 'common';

interface IndexedOperation {
  readonly operationId: string;
  readonly path: string;
  readonly method: string;
  readonly operation: JsonRecord;
}

interface ResolvedResponseSpec {
  readonly schema: AnySchemaObject | null;
  readonly expectsEmptyBody: boolean;
  readonly isErrorEnvelope: boolean;
  readonly retryAfterHeaderSchema: AnySchemaObject | null;
  /** Declared media types other than JSON (an image, `text/event-stream`); the body is then bytes, not checked against a schema. */
  readonly binaryMediaTypes: readonly string[];
}

export interface ContractRequestInput {
  readonly operationId: string;
  /** The request's Content-Type header; null or absent for a request without a body. */
  readonly contentType?: string | null;
  /** Parsed JSON for a JSON request; the bytes (Uint8Array, ArrayBuffer, Blob or string) for a binary one. */
  readonly body?: unknown;
}

/** Bytes: a request body is binary only as bytes. */
const isBinaryRequestBody = (value: unknown): boolean =>
  value instanceof Uint8Array || value instanceof ArrayBuffer || (typeof Blob !== 'undefined' && value instanceof Blob);

/** A binary response body is bytes, or a string (a stream such as SSE text is accepted too). */
const isBinaryBody = (value: unknown): boolean => isBinaryRequestBody(value) || typeof value === 'string';

/** What the contract declares for the request body of an operation. */
export interface ContractRequestBodyOperation {
  readonly operationId: string;
  readonly method: string;
  /** The path with its `{parameters}`, below the API prefix. */
  readonly path: string;
  readonly mediaTypes: readonly string[];
}

export interface ContractResponseInput {
  readonly operationId: string;
  readonly status: number;
  readonly body?: unknown;
  readonly headers?: Headers | Readonly<Record<string, string | undefined>> | null;
  readonly contentType?: string | null;
}

export interface ContractValidationResult {
  readonly valid: boolean;
  readonly operationId: string;
  readonly status: number;
  readonly errors: readonly string[];
}

export interface ContractValidator {
  validateResponse(input: ContractResponseInput): ContractValidationResult;
  assertValidResponse(input: ContractResponseInput): void;
  /**
   * Validates a request body against the operation's `requestBody`: its media type must be one the
   * operation declares, a JSON body must match the schema, a binary one (`application/octet-stream`,
   * `format: binary`) must be bytes.
   */
  validateRequest(input: ContractRequestInput): ContractValidationResult;
  /** Every operation whose contract declares a `requestBody`, with its media types. */
  requestBodyOperations(): readonly ContractRequestBodyOperation[];
  validateFetchResponse(operationId: string, response: Response): Promise<{
    readonly result: ContractValidationResult;
    readonly body: unknown;
  }>;
  assertValidFetchResponse(operationId: string, response: Response): Promise<unknown>;
  /** Compiles the validator of every declared operation and status now instead of on first use. */
  precompile(): void;
  /**
   * Validates one SSE frame of a streaming operation against the operation's
   * `x-motif-event-schema`; the SSE `event` name must equal the data's `type`.
   */
  validateEventFrame(input: ContractEventFrameInput): ContractValidationResult;
  assertValidEventFrame(input: ContractEventFrameInput): void;
  /** The operationId behind a method and a request path below the API prefix, or null. */
  findOperationId(method: string, path: string): string | null;
}

export interface ContractEventFrameInput {
  readonly operationId: string;
  /** The SSE `event` field. */
  readonly event: string | null;
  /** The parsed JSON of the SSE `data` field. */
  readonly data: unknown;
}

const HTTP_METHODS = new Set(['get', 'post', 'put', 'patch', 'delete', 'head', 'options']);

function decodePointerToken(token: string): string {
  return token.replace(/~1/g, '/').replace(/~0/g, '~');
}

function resolveJsonPointer(doc: unknown, pointer: string): unknown {
  if (pointer === '' || pointer === '#') {
    return doc;
  }
  const normalized = pointer.startsWith('#/') ? pointer.slice(2) : pointer.replace(/^#/, '');
  const segments = normalized.split('/').map(decodePointerToken);
  let current: unknown = doc;
  for (const segment of segments) {
    if (Array.isArray(current)) {
      const index = Number.parseInt(segment, 10);
      current = Number.isInteger(index) ? current[index] : undefined;
    } else if (isPlainRecord(current)) {
      current = current[segment];
    } else {
      current = undefined;
    }
    if (current === undefined) {
      throw new Error(`Unresolvable JSON pointer "#/${segments.join('/')}"`);
    }
  }
  return current;
}

function resolveRefTarget(
  ref: string,
  currentDoc: DocName,
): { readonly doc: DocName; readonly pointer: string } {
  const hashIndex = ref.indexOf('#');
  const filePart = hashIndex === -1 ? ref : ref.slice(0, hashIndex);
  const pointer = hashIndex === -1 ? '#' : ref.slice(hashIndex);

  if (filePart === '') {
    return { doc: currentDoc, pointer };
  }
  if (filePart === './common.yaml' || filePart === 'common.yaml') {
    return { doc: 'common', pointer };
  }
  if (filePart === './app-api.yaml' || filePart === 'app-api.yaml') {
    return { doc: 'app-api', pointer };
  }
  throw new Error(`Unsupported $ref file target "${ref}"`);
}

function dereferenceNode(
  node: unknown,
  currentDoc: DocName,
  docs: Record<DocName, JsonRecord>,
  visitedRefs: Set<string>,
): unknown {
  if (Array.isArray(node)) {
    return node.map((item) => dereferenceNode(item, currentDoc, docs, visitedRefs));
  }
  if (!isPlainRecord(node)) {
    return node;
  }

  if (typeof node.$ref === 'string') {
    const target = resolveRefTarget(node.$ref, currentDoc);
    const refKey = `${target.doc}${target.pointer}`;
    if (visitedRefs.has(refKey)) {
      throw new Error(`Circular $ref detected at "${refKey}"`);
    }
    const nextVisited = new Set(visitedRefs);
    nextVisited.add(refKey);

    const rawTarget = resolveJsonPointer(docs[target.doc], target.pointer);
    const resolvedTarget = dereferenceNode(rawTarget, target.doc, docs, nextVisited);
    if (!isPlainRecord(resolvedTarget)) {
      return resolvedTarget;
    }

    const merged: JsonRecord = { ...resolvedTarget };
    for (const [key, value] of Object.entries(node)) {
      if (key !== '$ref') {
        merged[key] = dereferenceNode(value, currentDoc, docs, visitedRefs);
      }
    }
    return merged;
  }

  const out: JsonRecord = {};
  for (const [key, value] of Object.entries(node)) {
    out[key] = dereferenceNode(value, currentDoc, docs, visitedRefs);
  }
  return out;
}

function normalizeSchemaNode(node: unknown, insideAllOfBranch = false): unknown {
  if (Array.isArray(node)) {
    return node.map((item) => normalizeSchemaNode(item, false));
  }
  if (!isPlainRecord(node)) {
    return node;
  }

  const out: JsonRecord = {};
  for (const [key, value] of Object.entries(node)) {
    if (key.startsWith('x-')) {
      continue;
    }
    if (key === 'allOf' && Array.isArray(value)) {
      out.allOf = value.map((branch) => normalizeSchemaNode(branch, true));
      continue;
    }
    if (key === 'oneOf' && Array.isArray(value)) {
      out.oneOf = value.map((branch) => normalizeSchemaNode(branch, false));
      continue;
    }
    if (key === 'anyOf' && Array.isArray(value)) {
      out.anyOf = value.map((branch) => normalizeSchemaNode(branch, false));
      continue;
    }
    if (key === 'properties' && isPlainRecord(value)) {
      const normalizedProps: JsonRecord = {};
      for (const [propName, propSchema] of Object.entries(value)) {
        normalizedProps[propName] = normalizeSchemaNode(propSchema, false);
      }
      out.properties = normalizedProps;
      continue;
    }
    if (key === 'items') {
      out.items = normalizeSchemaNode(value, false);
      continue;
    }
    if (key === 'additionalProperties' && isPlainRecord(value)) {
      out.additionalProperties = normalizeSchemaNode(value, false);
      continue;
    }
    out[key] = value;
  }

  if (Array.isArray(out.allOf)) {
    const hasObjectBranch = out.allOf.some(
      (branch) =>
        isPlainRecord(branch) &&
        (branch.type === 'object' || isPlainRecord(branch.properties) || Array.isArray(branch.allOf)),
    );
    if (hasObjectBranch) {
      if (out.type === undefined) {
        out.type = 'object';
      }
      if (out.unevaluatedProperties === undefined && out.additionalProperties === undefined) {
        out.unevaluatedProperties = false;
      }
    }
  } else if (!insideAllOfBranch) {
    const isObjectSchema = out.type === 'object' || isPlainRecord(out.properties);
    if (
      isObjectSchema &&
      out.additionalProperties === undefined &&
      out.unevaluatedProperties === undefined
    ) {
      out.additionalProperties = false;
    }
  }

  return out;
}

function extractErrorCodeStatusMap(commonDoc: JsonRecord): Map<string, number> {
  const map = new Map<string, number>();
  const errorCodeSchema = resolveJsonPointer(commonDoc, '#/components/schemas/ErrorCode');
  if (!isPlainRecord(errorCodeSchema) || !Array.isArray(errorCodeSchema.oneOf)) {
    throw new Error('common.yaml is missing components.schemas.ErrorCode.oneOf');
  }
  for (const entry of errorCodeSchema.oneOf) {
    if (
      isPlainRecord(entry) &&
      typeof entry.const === 'string' &&
      typeof entry['x-motif-status'] === 'number'
    ) {
      map.set(entry.const, entry['x-motif-status']);
    }
  }
  return map;
}

function indexOperations(appApiDoc: JsonRecord): Map<string, IndexedOperation> {
  const index = new Map<string, IndexedOperation>();
  const paths = appApiDoc.paths;
  if (!isPlainRecord(paths)) {
    throw new Error('app-api.yaml is missing top-level paths object');
  }
  for (const [pathPattern, pathItem] of Object.entries(paths)) {
    if (!isPlainRecord(pathItem)) {
      continue;
    }
    for (const [method, op] of Object.entries(pathItem)) {
      if (!HTTP_METHODS.has(method.toLowerCase()) || !isPlainRecord(op)) {
        continue;
      }
      if (typeof op.operationId === 'string') {
        index.set(op.operationId, {
          operationId: op.operationId,
          path: pathPattern,
          method: method.toUpperCase(),
          operation: op,
        });
      }
    }
  }
  return index;
}

function readHeader(
  headers: Headers | Readonly<Record<string, string | undefined>> | null | undefined,
  name: string,
): string | null {
  if (!headers) {
    return null;
  }
  if (headers instanceof Headers) {
    return headers.get(name);
  }
  const target = name.toLowerCase();
  for (const [key, value] of Object.entries(headers)) {
    if (key.toLowerCase() === target && typeof value === 'string') {
      return value;
    }
  }
  return null;
}

function formatAjvErrors(errors: readonly ErrorObject[] | null | undefined): string[] {
  if (!errors || errors.length === 0) {
    return ['Unknown JSON Schema validation failure'];
  }
  return errors.map((err) => {
    const location = err.instancePath || '/';
    const params = Object.keys(err.params).length > 0 ? ` ${JSON.stringify(err.params)}` : '';
    return `${location}: ${err.message ?? err.keyword}${params}`;
  });
}

function isErrorEnvelopeRef(rawResponse: unknown, resolvedSchema: AnySchemaObject | null): boolean {
  if (isPlainRecord(rawResponse) && typeof rawResponse.$ref === 'string') {
    const ref = rawResponse.$ref;
    if (
      ref.includes('#/components/responses/') &&
      !ref.endsWith('/SessionControlAccepted')
    ) {
      return true;
    }
  }
  if (
    resolvedSchema &&
    isPlainRecord(resolvedSchema.properties) &&
    isPlainRecord(resolvedSchema.properties.error) &&
    Array.isArray(resolvedSchema.required) &&
    resolvedSchema.required.includes('error')
  ) {
    return true;
  }
  return false;
}

/**
 * Builds an OpenAPI 3.1 + JSON Schema Draft 2020-12 response validator
 * directly from contracts/openapi/app-api.yaml and common.yaml.
 */
export function createContractValidator(
  appApiYamlText: string = defaultAppApiYaml,
  commonYamlText: string = defaultCommonYaml,
): ContractValidator {
  const parsedAppApi = YAML.parse(appApiYamlText) as unknown;
  const parsedCommon = YAML.parse(commonYamlText) as unknown;
  if (!isPlainRecord(parsedAppApi) || !isPlainRecord(parsedCommon)) {
    throw new Error('OpenAPI contract YAML documents must parse to objects');
  }

  const docs: Record<DocName, JsonRecord> = {
    'app-api': parsedAppApi,
    common: parsedCommon,
  };
  const operations = indexOperations(parsedAppApi);
  const errorCodeStatusMap = extractErrorCodeStatusMap(parsedCommon);

  const ajv = new Ajv2020({
    strict: true,
    allowUnionTypes: true,
    allErrors: true,
  });
  addFormats(ajv);

  const compiledSpecs = new Map<string, ResolvedResponseSpec>();
  const compiledValidators = new Map<string, ValidateFunction>();
  const compiledHeaderValidators = new Map<string, ValidateFunction>();
  // Many operation/status pairs resolve to the same dereferenced schema (above all the shared
  // ErrorResponse envelope with its ErrorCode enum). Compiling each copy again made the first
  // tests of a file slow enough to hit the 5 s test timeout under parallel load, so one
  // compiled function is shared per distinct schema.
  const validatorsBySchema = new Map<string, ValidateFunction>();
  function compileSchema(schema: AnySchemaObject): ValidateFunction {
    const key = JSON.stringify(schema);
    const cached = validatorsBySchema.get(key);
    if (cached !== undefined) {
      return cached;
    }
    const compiled = ajv.compile(schema);
    validatorsBySchema.set(key, compiled);
    return compiled;
  }

  function getResolvedSpec(operationId: string, status: number): ResolvedResponseSpec | string {
    const cacheKey = `${operationId}:${status}`;
    const cached = compiledSpecs.get(cacheKey);
    if (cached !== undefined) {
      return cached;
    }

    const opEntry = operations.get(operationId);
    if (!opEntry) {
      return `Unknown operationId "${operationId}" in app-api.yaml`;
    }

    const responses = isPlainRecord(opEntry.operation.responses) ? opEntry.operation.responses : {};
    let rawResponse: unknown = responses[String(status)];

    if (rawResponse === undefined) {
      // Document-level cross-cutting responses documented in app-api.yaml lines 40-46.
      if (status === 413) {
        rawResponse = { $ref: './common.yaml#/components/responses/PayloadTooLarge' };
      } else if (status === 429) {
        rawResponse = { $ref: './common.yaml#/components/responses/TooManyRequests' };
      } else if (status === 500 && operationId !== 'getReadiness') {
        rawResponse = { $ref: './common.yaml#/components/responses/InternalError' };
      } else if (status === 503 && operationId !== 'getReadiness') {
        rawResponse = { $ref: './common.yaml#/components/responses/ServiceUnavailable' };
      }
    }

    if (rawResponse === undefined) {
      return `Operation "${operationId}" (${opEntry.method} ${opEntry.path}) does not allow HTTP status ${status}`;
    }

    const dereferencedResponse = dereferenceNode(rawResponse, 'app-api', docs, new Set());
    if (!isPlainRecord(dereferencedResponse)) {
      return `Operation "${operationId}" status ${status} resolved to a non-object response spec`;
    }

    let retryAfterHeaderSchema: AnySchemaObject | null = null;
    if (
      isPlainRecord(dereferencedResponse.headers) &&
      isPlainRecord(dereferencedResponse.headers['Retry-After']) &&
      isPlainRecord(dereferencedResponse.headers['Retry-After'].schema)
    ) {
      retryAfterHeaderSchema = normalizeSchemaNode(
        dereferencedResponse.headers['Retry-After'].schema,
      ) as AnySchemaObject;
    }

    const content = isPlainRecord(dereferencedResponse.content) ? dereferencedResponse.content : null;
    const jsonContent = content && isPlainRecord(content['application/json']) ? content['application/json'] : null;
    const rawSchema = jsonContent && jsonContent.schema !== undefined ? jsonContent.schema : null;
    const binaryMediaTypes = content && !jsonContent ? Object.keys(content) : [];

    if (rawSchema === null) {
      const spec: ResolvedResponseSpec = {
        schema: null,
        expectsEmptyBody: !content,
        isErrorEnvelope: false,
        retryAfterHeaderSchema,
        binaryMediaTypes,
      };
      compiledSpecs.set(cacheKey, spec);
      return spec;
    }

    const normalizedSchema = normalizeSchemaNode(rawSchema) as AnySchemaObject;
    const bodyValidator = compileSchema(normalizedSchema);
    const headerValidator =
      retryAfterHeaderSchema !== null ? compileSchema(retryAfterHeaderSchema) : null;

    const spec: ResolvedResponseSpec = {
      schema: normalizedSchema,
      expectsEmptyBody: false,
      isErrorEnvelope: isErrorEnvelopeRef(rawResponse, normalizedSchema),
      retryAfterHeaderSchema,
      binaryMediaTypes: [],
    };
    compiledValidators.set(cacheKey, bodyValidator);
    if (headerValidator !== null) {
      compiledHeaderValidators.set(`${cacheKey}:Retry-After`, headerValidator);
    }
    compiledSpecs.set(cacheKey, spec);
    return spec;
  }

  function validateResponse(input: ContractResponseInput): ContractValidationResult {
    const specOrError = getResolvedSpec(input.operationId, input.status);
    if (typeof specOrError === 'string') {
      return {
        valid: false,
        operationId: input.operationId,
        status: input.status,
        errors: [specOrError],
      };
    }

    const errors: string[] = [];

    if (specOrError.retryAfterHeaderSchema !== null) {
      const retryAfter = readHeader(input.headers, 'Retry-After');
      if (retryAfter !== null) {
        if (!/^\d+$/.test(retryAfter.trim())) {
          errors.push(`Retry-After header must be an integer >= 1, got "${retryAfter}"`);
        } else {
          const headerValidate = compiledHeaderValidators.get(
            `${input.operationId}:${input.status}:Retry-After`,
          );
          const parsedInt = Number.parseInt(retryAfter.trim(), 10);
          if (headerValidate && !headerValidate(parsedInt)) {
            errors.push(...formatAjvErrors(headerValidate.errors));
          }
        }
      }
    }

    if (specOrError.binaryMediaTypes.length > 0) {
      // A binary answer (getLibraryCover): a declared media type (a wildcard such as `image/*` matches its family) and bytes.
      const declared = (input.contentType ?? readHeader(input.headers, 'Content-Type') ?? '').split(';', 1)[0]?.trim().toLowerCase() ?? '';
      const matches = specOrError.binaryMediaTypes.some((type) =>
        type.endsWith('/*') ? declared.startsWith(type.slice(0, -1)) : type === declared,
      );
      if (!matches) {
        errors.push(`Expected Content-Type ${specOrError.binaryMediaTypes.join(' or ')}, got "${declared}"`);
      }
      if (!isBinaryBody(input.body)) {
        errors.push('Expected a binary response body');
      }
      return { valid: errors.length === 0, operationId: input.operationId, status: input.status, errors };
    }

    if (specOrError.expectsEmptyBody) {
      if (input.body !== undefined && input.body !== null && input.body !== '') {
        errors.push(
          `Status ${input.status} expects an empty response body, got ${JSON.stringify(input.body)}`,
        );
      }
      return {
        valid: errors.length === 0,
        operationId: input.operationId,
        status: input.status,
        errors,
      };
    }

    const effectiveContentType =
      input.contentType ?? readHeader(input.headers, 'Content-Type');
    if (effectiveContentType !== null) {
      const mediaType = effectiveContentType.split(';', 1)[0]?.trim().toLowerCase();
      if (mediaType !== 'application/json') {
        errors.push(`Expected Content-Type application/json, got "${effectiveContentType}"`);
      }
    }

    const validate = compiledValidators.get(`${input.operationId}:${input.status}`);
    if (!validate) {
      errors.push(
        `Missing compiled validator for "${input.operationId}" status ${input.status}`,
      );
      return {
        valid: false,
        operationId: input.operationId,
        status: input.status,
        errors,
      };
    }

    const bodyValid = validate(input.body);
    if (!bodyValid) {
      errors.push(...formatAjvErrors(validate.errors));
    }

    if (
      specOrError.isErrorEnvelope &&
      isPlainRecord(input.body) &&
      isPlainRecord(input.body.error) &&
      typeof input.body.error.code === 'string'
    ) {
      const code = input.body.error.code;
      const expectedStatus = errorCodeStatusMap.get(code);
      if (expectedStatus === undefined) {
        errors.push(`ErrorCode "${code}" is not defined in common.yaml`);
      } else if (expectedStatus !== input.status) {
        errors.push(
          `ErrorCode "${code}" requires HTTP status ${expectedStatus} (x-motif-status), got ${input.status}`,
        );
      }
    }

    return {
      valid: errors.length === 0,
      operationId: input.operationId,
      status: input.status,
      errors,
    };
  }

  const compiledRequestValidators = new Map<string, ValidateFunction | null>();

  /** The request body validator of an operation per declared media type; null for a binary body. */
  function requestSpec(operationId: string): { readonly media: ReadonlyMap<string, ValidateFunction | null>; readonly required: boolean } | string {
    const opEntry = operations.get(operationId);
    if (!opEntry) {
      return `Unknown operationId "${operationId}" in app-api.yaml`;
    }
    const rawBody = opEntry.operation.requestBody;
    const media = new Map<string, ValidateFunction | null>();
    if (rawBody === undefined) {
      return { media, required: false };
    }
    const body = dereferenceNode(rawBody, 'app-api', docs, new Set());
    const content = isPlainRecord(body) && isPlainRecord(body.content) ? body.content : {};
    for (const [type, entry] of Object.entries(content)) {
      const key = `${operationId}:${type}`;
      if (!compiledRequestValidators.has(key)) {
        const schema = isPlainRecord(entry) ? entry.schema : undefined;
        const isJson = type === 'application/json' && schema !== undefined;
        compiledRequestValidators.set(key, isJson ? compileSchema(normalizeSchemaNode(schema) as AnySchemaObject) : null);
      }
      media.set(type, compiledRequestValidators.get(key) ?? null);
    }
    return { media, required: isPlainRecord(body) && body.required === true };
  }

  function validateRequest(input: ContractRequestInput): ContractValidationResult {
    const base = { operationId: input.operationId, status: 0 };
    const spec = requestSpec(input.operationId);
    if (typeof spec === 'string') {
      return { ...base, valid: false, errors: [spec] };
    }
    const errors: string[] = [];
    const mediaType = (input.contentType ?? '').split(';', 1)[0]?.trim().toLowerCase() ?? '';
    if (input.body === undefined) {
      if (spec.required) {
        errors.push('The operation requires a request body');
      }
    } else if (spec.media.size === 0) {
      errors.push('The operation takes no request body');
    } else if (!spec.media.has(mediaType)) {
      errors.push(`Request Content-Type "${mediaType}" is not one of ${[...spec.media.keys()].join(', ')}`);
    } else {
      const validate = spec.media.get(mediaType);
      if (validate === null || validate === undefined) {
        if (!isBinaryRequestBody(input.body)) {
          errors.push('Expected a binary request body (bytes)');
        }
      } else if (!validate(input.body)) {
        errors.push(...formatAjvErrors(validate.errors));
      }
    }
    return { ...base, valid: errors.length === 0, errors };
  }

  function requestBodyOperations(): readonly ContractRequestBodyOperation[] {
    const found: ContractRequestBodyOperation[] = [];
    for (const [operationId, entry] of operations) {
      const spec = requestSpec(operationId);
      if (typeof spec !== 'string' && entry.operation.requestBody !== undefined) {
        found.push({ operationId, method: entry.method, path: entry.path, mediaTypes: [...spec.media.keys()] });
      }
    }
    return found;
  }

  function assertValidResponse(input: ContractResponseInput): void {
    const result = validateResponse(input);
    if (!result.valid) {
      throw new Error(
        `Contract validation failed for operation "${result.operationId}" (HTTP ${result.status}):\n- ${result.errors.join('\n- ')}`,
      );
    }
  }

  async function validateFetchResponse(
    operationId: string,
    response: Response,
  ): Promise<{ readonly result: ContractValidationResult; readonly body: unknown }> {
    const clone = response.clone();
    const mediaType = (response.headers.get('Content-Type') ?? '').split(';', 1)[0]?.trim().toLowerCase() ?? '';
    if (/^(image|audio)\//.test(mediaType) || mediaType === 'application/octet-stream') {
      // A binary answer is not parsed; the validator checks its media type.
      const bytes = new Uint8Array(await clone.arrayBuffer());
      const result = validateResponse({ operationId, status: response.status, body: bytes, headers: response.headers });
      return { result, body: bytes };
    }
    const rawText = await clone.text();
    let parsedBody: unknown;

    if (rawText.length === 0) {
      parsedBody = undefined;
    } else {
      try {
        parsedBody = JSON.parse(rawText) as unknown;
      } catch {
        parsedBody = rawText;
      }
    }

    const result = validateResponse({
      operationId,
      status: response.status,
      body: parsedBody,
      headers: response.headers,
    });
    return { result, body: parsedBody };
  }

  async function assertValidFetchResponse(operationId: string, response: Response): Promise<unknown> {
    const { result, body } = await validateFetchResponse(operationId, response);
    if (!result.valid) {
      throw new Error(
        `Contract validation failed for operation "${result.operationId}" (HTTP ${result.status}):\n- ${result.errors.join('\n- ')}`,
      );
    }
    return body;
  }

  const eventValidators = new Map<string, ValidateFunction>();

  function getEventValidator(operationId: string): ValidateFunction | string {
    const cached = eventValidators.get(operationId);
    if (cached !== undefined) {
      return cached;
    }
    const opEntry = operations.get(operationId);
    if (!opEntry) {
      return `Unknown operationId "${operationId}" in app-api.yaml`;
    }
    const responses = isPlainRecord(opEntry.operation.responses) ? opEntry.operation.responses : {};
    const ok = responses['200'];
    const content = isPlainRecord(ok) && isPlainRecord(ok.content) ? ok.content : null;
    const stream =
      content && isPlainRecord(content['text/event-stream']) ? content['text/event-stream'] : null;
    const rawSchema = stream ? stream['x-motif-event-schema'] : undefined;
    if (rawSchema === undefined) {
      return `Operation "${operationId}" declares no x-motif-event-schema`;
    }
    const resolved = dereferenceNode(rawSchema, 'app-api', docs, new Set());
    const compiled = compileSchema(normalizeSchemaNode(resolved) as AnySchemaObject);
    eventValidators.set(operationId, compiled);
    return compiled;
  }

  function validateEventFrame(input: ContractEventFrameInput): ContractValidationResult {
    const base = { operationId: input.operationId, status: 200 };
    const validate = getEventValidator(input.operationId);
    if (typeof validate === 'string') {
      return { ...base, valid: false, errors: [validate] };
    }
    const errors: string[] = [];
    if (!validate(input.data)) {
      errors.push(...formatAjvErrors(validate.errors));
    }
    const type = isPlainRecord(input.data) ? input.data.type : undefined;
    if (input.event !== type) {
      errors.push(
        `SSE event name "${String(input.event)}" must equal the data type "${String(type)}"`,
      );
    }
    return { ...base, valid: errors.length === 0, errors };
  }

  function assertValidEventFrame(input: ContractEventFrameInput): void {
    const result = validateEventFrame(input);
    if (!result.valid) {
      throw new Error(
        `Contract validation failed for operation "${result.operationId}" (event frame):\n- ${result.errors.join('\n- ')}`,
      );
    }
  }

  const operationPatterns = [...operations.values()].map((entry) => {
    const source = entry.path
      .split('/')
      .map((segment) =>
        /^\{.+\}$/.test(segment) ? '[^/]+' : segment.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'),
      )
      .join('/');
    return {
      operationId: entry.operationId,
      method: entry.method,
      pattern: new RegExp(`^${source}/?$`),
    };
  });

  function findOperationId(method: string, path: string): string | null {
    const upper = method.toUpperCase();
    const match = operationPatterns.find(
      (candidate) => candidate.method === upper && candidate.pattern.test(path),
    );
    return match?.operationId ?? null;
  }

  function precompile(): void {
    for (const [operationId, entry] of operations) {
      const responses = isPlainRecord(entry.operation.responses) ? entry.operation.responses : {};
      const statuses = new Set<number>([413, 429, 500, 503]);
      for (const key of Object.keys(responses)) {
        const status = Number(key);
        if (Number.isInteger(status)) {
          statuses.add(status);
        }
      }
      for (const status of statuses) {
        getResolvedSpec(operationId, status);
      }
    }
  }

  return {
    validateResponse,
    validateRequest,
    requestBodyOperations,
    assertValidResponse,
    validateFetchResponse,
    assertValidFetchResponse,
    precompile,
    validateEventFrame,
    assertValidEventFrame,
    findOperationId,
  };
}

let defaultValidator: ContractValidator | null = null;

function getDefaultValidator(): ContractValidator {
  if (defaultValidator === null) {
    defaultValidator = createContractValidator();
  }
  return defaultValidator;
}

/**
 * Builds the shared validator and compiles every response schema once. Test files call it in
 * beforeAll, so the one-off YAML parsing and Ajv compilation (about a second, several under
 * parallel load) is not charged to whichever test happens to validate first.
 */
export function prepareContractValidator(): void {
  getDefaultValidator().precompile();
}

/** Validates a mock response payload and headers against app-api.yaml and common.yaml. */
export function validateContractResponse(input: ContractResponseInput): ContractValidationResult {
  return getDefaultValidator().validateResponse(input);
}

/** Asserts that a mock response payload matches app-api.yaml and common.yaml, naming the operationId on failure. */
export function assertContractResponse(input: ContractResponseInput): void {
  getDefaultValidator().assertValidResponse(input);
}

/** Validates a request body (JSON or binary) against the operation's `requestBody` in app-api.yaml. */
export function validateContractRequest(input: ContractRequestInput): ContractValidationResult {
  return getDefaultValidator().validateRequest(input);
}

/** Every operation whose contract declares a `requestBody`. */
export function contractRequestBodyOperations(): readonly ContractRequestBodyOperation[] {
  return getDefaultValidator().requestBodyOperations();
}

/** Validates a Fetch API Response returned by MSW against app-api.yaml and common.yaml. */
export function validateContractFetchResponse(
  operationId: string,
  response: Response,
): Promise<{ readonly result: ContractValidationResult; readonly body: unknown }> {
  return getDefaultValidator().validateFetchResponse(operationId, response);
}

/** Asserts a Fetch API Response matches app-api.yaml and common.yaml and returns its parsed JSON body. */
export function assertContractFetchResponse(
  operationId: string,
  response: Response,
): Promise<unknown> {
  return getDefaultValidator().assertValidFetchResponse(operationId, response);
}

/** Asserts one SSE frame matches the operation's event schema, naming the operationId on failure. */
export function assertContractEventFrame(input: ContractEventFrameInput): void {
  getDefaultValidator().assertValidEventFrame(input);
}

/** The operationId behind a method and a request path below the API prefix, or null. */
export function findContractOperationId(method: string, path: string): string | null {
  return getDefaultValidator().findOperationId(method, path);
}
