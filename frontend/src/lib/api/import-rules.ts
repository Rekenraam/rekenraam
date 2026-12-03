import type { QueryClient } from '@tanstack/svelte-query';
import type { components } from '#lib/api/schema.js';
import { APIClientError, apiClient, toAPIClientError, toNetworkError } from '#lib/api/client.ts';
import { changesCategories } from '#lib/api/categories.ts';

export type ImportRule = components['schemas']['ImportRuleResponse'];
export type CreateImportRuleRequest = components['schemas']['CreateImportRuleRequest'];
export type UpdateImportRuleRequest = components['schemas']['UpdateImportRuleRequest'];

export const importRulesQueryKey = ['api', 'import-rules'] as const;

/**
 * Whether a successful write to this API path can change what a rule shows:
 * its payee's, tags' or category's name and state. The shell refreshes the
 * rules after one, so a cached Rules view never keeps an archived target
 * looking active (https://github.com/Rekenraam/rekenraam/issues/64, PR 118
 * review).
 */
export function changesImportRuleTargets(path: string): boolean {
  return path.startsWith('/api/v1/payees/') || path.startsWith('/api/v1/tags/') || changesCategories(path);
}

/**
 * Refreshes the rules after a write that changed their targets. A read still
 * in flight saw the targets before that write; left alone it would land
 * after the invalidation and mark the rules fresh with what it saw, so it is
 * cancelled first (PR 118 review).
 */
export async function refreshImportRules(queryClient: QueryClient): Promise<void> {
  await queryClient.cancelQueries({ queryKey: importRulesQueryKey });
  void queryClient.invalidateQueries({ queryKey: importRulesQueryKey });
}

export function importRulesQueryOptions() {
  return { queryKey: importRulesQueryKey, queryFn: listImportRules, staleTime: 10_000 };
}

export async function listImportRules(): Promise<components['schemas']['ListImportRulesResponse']> {
  return request(() => apiClient.GET('/api/v1/import-rules'));
}

export async function createImportRule(input: CreateImportRuleRequest, csrfToken: string): Promise<ImportRule> {
  return request(() => apiClient.POST('/api/v1/import-rules', {
    params: { header: { 'X-CSRF-Token': csrfToken } }, body: input
  }));
}

export async function updateImportRule(ruleID: number, input: UpdateImportRuleRequest, csrfToken: string): Promise<ImportRule> {
  return request(() => apiClient.PATCH('/api/v1/import-rules/{rule_id}', {
    params: { path: { rule_id: ruleID }, header: { 'X-CSRF-Token': csrfToken } }, body: input
  }));
}

export async function deleteImportRule(ruleID: number, csrfToken: string): Promise<void> {
  try {
    const { error, response } = await apiClient.DELETE('/api/v1/import-rules/{rule_id}', {
      params: { path: { rule_id: ruleID }, header: { 'X-CSRF-Token': csrfToken } }
    });
    if (response.ok) return;
    throw toAPIClientError(response, error);
  } catch (error) {
    if (error instanceof APIClientError) throw error;
    throw toNetworkError(error);
  }
}

async function request<T>(call: () => Promise<{ data?: T; error?: unknown; response: Response }>): Promise<T> {
  try {
    const { data, error, response } = await call();
    if (data !== undefined) return data;
    throw toAPIClientError(response, error);
  } catch (error) {
    if (error instanceof APIClientError) throw error;
    throw toNetworkError(error);
  }
}
