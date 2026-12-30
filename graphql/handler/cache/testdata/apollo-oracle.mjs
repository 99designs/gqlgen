// Optional oracle; Go tests do not require Node or install any packages.
// Copy this file, apollo-matrix.json, and schema.graphql into a temporary directory,
// then run `npm install --no-save --no-package-lock @apollo/server@6.0.1 graphql@17.1.0`
// and `node apollo-oracle.mjs` there.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { ApolloServer, HeaderMap } from '@apollo/server';
import { ApolloServerPluginCacheControl } from '@apollo/server/plugin/cacheControl';
import { buildSchema } from 'graphql';

const read = (name) => readFileSync(new URL(name, import.meta.url), 'utf8');
const cases = JSON.parse(read('apollo-matrix.json'));
const sdl = read('schema.graphql');
const cat = { __typename: 'Cat', name: 'Kit', lives: 9 };
const item = { id: 1, child: { id: 2 } };

async function run(tc) {
  let source = sdl;
  for (let i = 0; i < (tc.replace?.length ?? 0); i += 2) {
    assert(source.includes(tc.replace[i]), 'schema substitution must take effect');
    source = source.replace(tc.replace[i], tc.replace[i + 1]);
  }
  const schema = buildSchema(`${source}\ndirective @defer(if: Boolean = true, label: String) on FRAGMENT_SPREAD | INLINE_FRAGMENT`);
  const query = schema.getQueryType().getFields();
  query.ping.resolve = () => 'pong';
  query.deferItem.resolve = () => item;
  query.deferItems.resolve = () => [item, { ...item, id: 2 }];
  query.childProbe.resolve = () => ({ object: { id: 'child' } });
  query.viewer.resolve = () => ({ name: 'viewer', query: {} });
  query.animals.resolve = () => [{ __typename: 'Dog', name: 'Spot', barks: false }, cat];
  query.pets.resolve = () => [cat];
  query.maybeNonNull.resolve = (_, { v }, __, { cacheControl }) => {
    if (v === 'public') cacheControl.cacheHint.restrict({ maxAge: 40, scope: 'PUBLIC' });
    return v;
  };
  query.ctxMaybeNonNull.resolve = (_, { v }, __, { cacheControl }) => {
    const { cacheHint } = cacheControl;
    switch (v) {
      case 'replaceAge':
        cacheControl.setCacheHint({ maxAge: 100 });
        break;
      case 'replaceScope':
        cacheControl.setCacheHint({ scope: 'PUBLIC' });
        break;
      case 'ordered':
        assert.equal(cacheHint.maxAge, 25);
        assert.equal(cacheHint.scope, 'PRIVATE');
        cacheHint.restrict({ maxAge: 5 });
        cacheControl.setCacheHint({ maxAge: 100, scope: 'PUBLIC' });
        cacheHint.restrict({ maxAge: 15 });
        assert.equal(cacheHint.maxAge, 15);
        assert.equal(cacheHint.scope, 'PUBLIC');
        break;
      default:
        cacheHint.restrict({ maxAge: 100, scope: 'PUBLIC' });
    }
    return 'private';
  };
  query.strangeAnimal.resolve = (_, { kind }, __, { cacheControl }) => {
    if (kind === 'useCatHint') {
      const typeHint = cacheControl.cacheHintFromType(schema.getType('Cat'));
      assert.equal(typeHint.maxAge, 18);
      assert.equal(typeHint.scope, 'PRIVATE');
      cacheControl.cacheHint.restrict(typeHint);
    }
    return cat;
  };
  const itemFields = schema.getType('DeferItem').getFields();
  itemFields.slow.resolve = async () => 'resolved';
  itemFields.failing.resolve = () => { throw new Error('resolver failure'); };
  schema.getMutationType().getFields().touch.resolve = () => 'touched';

  let policy;
  const server = new ApolloServer({
    schema,
    csrfPrevention: false,
    plugins: [
      {
        async requestDidStart({ response }) {
          if (tc.existing) response.http.headers.set('cache-control', tc.existing);
          if (tc.cookie) response.http.headers.set('set-cookie', 'test=1');
          if (tc.status) response.http.status = tc.status;
          return {
            async didResolveOperation({ overallCachePolicy }) {
              if (tc.beforeAge) overallCachePolicy.restrict({ maxAge: tc.beforeAge, scope: 'PUBLIC' });
            },
            async willSendResponse({ overallCachePolicy }) {
              if (tc.afterAge) overallCachePolicy.restrict({ maxAge: tc.afterAge, scope: 'PRIVATE' });
              policy = `${overallCachePolicy.maxAge}, ${overallCachePolicy.scope}`;
            },
          };
        },
      },
      ApolloServerPluginCacheControl({
        defaultMaxAge: tc.defaultMaxAge,
        calculateHttpHeaders: tc.mode === 'if-cacheable' ? 'if-cacheable' : tc.mode !== 'disabled',
        validateDirectiveDefinition: !tc.skipValidation,
      }),
    ],
  });
  if (tc.reject) {
    await assert.rejects(server.start(), /@cacheControl.*does not match/);
    return;
  }
  await server.start();
  try {
    const method = tc.method ?? 'POST';
    const response = await server.executeHTTPGraphQLRequest({
      context: async () => ({}),
      httpGraphQLRequest: {
        method,
        headers: new HeaderMap([
          ['content-type', 'application/json'],
          ['accept', tc.incremental ? 'multipart/mixed; incrementalSpec=v0.2' : 'application/graphql-response+json'],
        ]),
        search: method === 'GET' ? `?${new URLSearchParams({ query: tc.query })}` : '',
        body: method === 'POST' ? { query: tc.query } : undefined,
      },
    });
    assert.equal(response.headers.get('cache-control') ?? '', tc.apollo);
    if (tc.policy) assert.equal(policy, tc.policy);
    if (tc.status) assert.equal(response.status, tc.status);
    if (tc.incremental) {
      assert.equal(response.body.kind, 'chunked');
      let body = '';
      for await (const part of response.body.asyncIterator) body += part;
      assert.match(body, /"hasNext":\s*true/);
      assert.match(body, /"slow":\s*"resolved"/);
    } else {
      assert.equal(response.body.kind, 'complete');
      const payload = JSON.parse(response.body.string);
      assert.equal(Boolean(payload.errors), Boolean(tc.errors), response.body.string);
    }
  } finally {
    await server.stop();
  }
}

let failures = 0;
for (const tc of cases) {
  try {
    await run(tc);
  } catch (error) {
    console.error(`${tc.name}: ${error.message}`);
    failures++;
  }
}
console.log(`Apollo Server 6.0.1: ${cases.length - failures}/${cases.length} cases matched`);
if (failures) process.exitCode = 1;
