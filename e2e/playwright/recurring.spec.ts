import type { Locator, Request, Response } from '@playwright/test';
import { expect, test, type Page } from './support/fixtures';
import { apiJSON, csrfTokenFor, ownerToday } from './support/api';
import { addDays } from './support/dates';
import { createCashAccount, readyForLedger } from './support/ledger';
import { expectNoAccessibilityViolations } from './support/a11y';
import { useDarkTheme } from './support/session';
import { observePageRequests, waitForPageReady } from './support/page-readiness';

async function templateForm(page:Page,name:string,account:string){
 await page.getByRole('button',{name:'New template',exact:true}).click();
 const dialog=page.getByRole('dialog',{name:'Recurring review'});
 await dialog.getByLabel('Template name').fill(name);
 await dialog.getByRole('combobox',{name:'Frequency',exact:true}).selectOption('daily');
 await dialog.getByLabel('Create drafts days ahead').fill('0');
 await dialog.getByLabel('Description',{exact:true}).fill(name);
 await dialog.getByRole('combobox',{name:'Account',exact:true}).selectOption({label:account});
 await dialog.getByLabel('Amount',{exact:true}).fill('12.34');
 await dialog.getByPlaceholder('Search categories').click();
 await dialog.locator('ul[role="listbox"] button[role="option"]').first().click();
 await expect(dialog.getByRole('region',{name:'Next five scheduled dates'}).locator('time')).toHaveCount(5);
 return dialog;
}
async function archive(page:Page,id:number){await apiJSON(page,'POST',`/api/v1/recurring/templates/${id}/archive`,await csrfTokenFor(page),{});}

test('[acceptance] recurring template creates a reviewable draft, edits and posts it explicitly',async({page})=>{
 const {csrfToken,currencyID}=await readyForLedger(page);
 const name=`Recurring salary ${Date.now()}`;
 const account=await createCashAccount(page,csrfToken,`${name} account`,currencyID);
 const tag=await apiJSON<{id:number;name:string}>(page,'POST','/api/v1/tags',csrfToken,{name:`Recurring tag ${Date.now()}`},[201]);
 await page.goto('/app/planning/recurring');
 const dialog=await templateForm(page,name,account.name);
 await dialog.getByRole('checkbox',{name:tag.name,exact:true}).check();
 await expectNoAccessibilityViolations(page,'recurring template editor');
 await page.screenshot({path:'/tmp/r9-template.png',fullPage:true});
 await dialog.getByRole('button',{name:'Save template',exact:true}).click();
 await expect(dialog).not.toBeVisible();
 const list=await apiJSON<{templates:Array<{id:number;name:string}>}>(page,'GET','/api/v1/recurring/templates');
 const template=list.templates.find(t=>t.name===name)!;
 try{
 await page.getByRole('button',{name:'Templates',exact:true}).click();
 const card=page.getByRole('article',{name,exact:true});
 await card.getByRole('button',{name:'Generate due drafts'}).click();
 const due=page.getByRole('article',{name,exact:true});
 await expect(due.getByRole('button',{name:'Post draft',exact:true})).toBeVisible();
 const inbox=await apiJSON<{items:Array<{template_id:number;transaction_id:number}>}>(page,'GET','/api/v1/recurring/due');
 const id=inbox.items.find(i=>i.template_id===template.id)!.transaction_id;
 let draft=await apiJSON<{status:string;tag_ids:number[];journal_entries:Array<{postings:Array<{quantity_value:string}>}>}>(page,'GET',`/api/v1/transactions/${id}`);
 expect(draft.status).toBe('draft');expect(draft.tag_ids).toEqual([tag.id]);
 await due.getByRole('button',{name:'Edit draft'}).click();
 const edit=page.getByRole('dialog');
 await edit.getByLabel('Amount',{exact:true}).nth(0).fill('-15.67');
 await edit.getByLabel('Amount',{exact:true}).nth(1).fill('15.67');
 await edit.getByRole('button',{name:'Save transaction',exact:true}).click();
 await expect(edit).not.toBeVisible();
 await expect(due).toContainText('15.67');
 draft=await apiJSON(page,'GET',`/api/v1/transactions/${id}`);expect(draft.status).toBe('draft');expect(draft.tag_ids).toEqual([tag.id]);
 await due.getByRole('button',{name:'Post draft',exact:true}).click();
 await expect(page.getByRole('heading',{name:'Review before posting'})).toBeVisible();
 await page.getByRole('dialog').getByRole('button',{name:'Confirm',exact:true}).click();
 await expect(due).not.toBeVisible();
 const posted=await apiJSON<{status:string}>(page,'GET',`/api/v1/transactions/${id}`);expect(posted.status).toBe('posted');
 }finally{await archive(page,template.id);}
});

test('[acceptance] recurring drafts remain reachable after archive and mobile discard never regenerates',async({page})=>{
 await page.setViewportSize({width:390,height:844});
 const {csrfToken,currencyID}=await readyForLedger(page);
 const name=`Recurring mobile ${Date.now()}`;
 const account=await createCashAccount(page,csrfToken,`${name} account`,currencyID);
 await page.goto('/app/planning/recurring');
 const dialog=await templateForm(page,name,account.name);
 await dialog.getByRole('button',{name:'Save template',exact:true}).click();
 await expect(dialog).not.toBeVisible();
 const list=await apiJSON<{templates:Array<{id:number;name:string}>}>(page,'GET','/api/v1/recurring/templates');
 const template=list.templates.find(t=>t.name===name)!;
 await page.getByRole('button',{name:'Templates',exact:true}).click();
 let card=page.getByRole('article',{name,exact:true});
 await card.getByRole('button',{name:'Generate due drafts'}).click();
 await expect(card.getByRole('button',{name:'Discard draft'})).toBeVisible();
 await page.getByRole('button',{name:'Templates',exact:true}).click();
 await card.getByRole('button',{name:'Scheduled occurrences'}).click();
 await card.getByRole('button',{name:'Skip occurrence',exact:true}).first().click();
 await page.getByRole('dialog').getByLabel('Reason for skipping').fill('Not needed next time');
 await page.getByRole('dialog').getByRole('button',{name:'Confirm',exact:true}).click();
 await expect(page.getByRole('dialog')).not.toBeVisible();
 await card.getByRole('button',{name:'Archive template',exact:true}).click();
 await page.getByRole('dialog').getByRole('button',{name:'Confirm',exact:true}).click();
 await expect(page.getByRole('dialog')).not.toBeVisible();
 await page.getByRole('button',{name:'Due for review',exact:true}).click();
 card=page.getByRole('article',{name,exact:true});
 await expect(card).toContainText('Archived template');
 await useDarkTheme(page);
 await expectNoAccessibilityViolations(page,'recurring mobile due inbox');
 await page.screenshot({path:'/tmp/r9-due-mobile.png',fullPage:true});
 await card.getByRole('button',{name:'Discard draft'}).click();
 await expectNoAccessibilityViolations(page,'recurring mobile discard confirmation');
 await page.getByRole('dialog').getByRole('button',{name:'Confirm',exact:true}).click();
 await expect(card).not.toBeVisible();
 const result=await apiJSON<{generated:number}>(page,'POST',`/api/v1/recurring/templates/${template.id}/run-now`,await csrfTokenFor(page),{});
 expect(result.generated).toBe(0);
 expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBe(true);
});

test('recurring inbox has loading, empty and recoverable error states',async({page})=>{
 await readyForLedger(page);
 let fail=true;
 await page.route('**/api/v1/recurring/due*',async route=>{
  if(fail)await route.fulfill({status:503,contentType:'application/json',body:JSON.stringify({error:{code:'RESOURCE_BUSY',message:'Busy'}})});
  else await route.fulfill({status:200,contentType:'application/json',body:JSON.stringify({items:[],next_cursor:null})});
 });
 await page.goto('/app/planning/recurring');
 await expect(page.getByText('Recurring entries unavailable')).toBeVisible({timeout:20000});
 fail=false;
 await page.getByRole('button',{name:'Refresh',exact:true}).last().click();
 await expect(page.getByText('Nothing to review',{exact:true})).toBeVisible();
 await expectNoAccessibilityViolations(page,'recurring empty inbox');
});

async function seedDue(page:Page,name:string,accountID:number,currencyID:number,enabled=true){
 const categories=await apiJSON<{categories:Array<{id:number;category_type:string;allows_postings:boolean}>}>(page,'GET','/api/v1/categories');
 const category=categories.categories.find(c=>c.category_type==='expense'&&c.allows_postings)!;
 const {today}=await apiJSON<{today:string}>(page,'GET','/api/v1/recurring/summary');
 const template=await apiJSON<{id:number}>(page,'POST','/api/v1/recurring/templates',await csrfTokenFor(page),{
  name,enabled,frequency:'daily',starts_on:today,lead_days:0,description:name,
  postings:[{account_id:accountID,commodity_id:currencyID,quantity_value:'-1000',quantity_scale:2},{account_id:category.id,commodity_id:currencyID,quantity_value:'1000',quantity_scale:2}]
 },[201]);
 return template;
}

test('bulk review preserves completed posts when a later draft fails',async({page})=>{
 const {csrfToken,currencyID}=await readyForLedger(page);
 const name=`Bulk recurring ${Date.now()}`;
 const account=await createCashAccount(page,csrfToken,name,currencyID);
 const first=await seedDue(page,`${name} first`,account.id,currencyID);
 const second=await seedDue(page,`${name} second`,account.id,currencyID);
 try{
 for(const t of [first,second])await apiJSON(page,'POST',`/api/v1/recurring/templates/${t.id}/run-now`,await csrfTokenFor(page),{});
 const inbox=await apiJSON<{items:Array<{template_id:number;transaction_id:number}>}>(page,'GET','/api/v1/recurring/due');
 const secondID=inbox.items.find(i=>i.template_id===second.id)!.transaction_id;
 await page.goto('/app/planning/recurring');
 const firstCard=page.getByRole('article',{name:`${name} first`,exact:true});
 const secondCard=page.getByRole('article',{name:`${name} second`,exact:true});
 await firstCard.getByRole('checkbox').check();await secondCard.getByRole('checkbox').check();
 await page.getByRole('button',{name:'Post selected drafts'}).click();
 await page.route(`**/api/v1/transactions/${secondID}/post`,route=>route.fulfill({status:503,contentType:'application/json',body:JSON.stringify({error:{code:'RESOURCE_BUSY',message:'Busy'}})}));
 await page.getByRole('dialog').getByRole('button',{name:'Confirm',exact:true}).click();
 await expect(firstCard).not.toBeVisible();
 const dialog=page.getByRole('dialog');
 await expect(dialog.getByText(`${name} second`,{exact:false})).toBeVisible();
 await expect(dialog.getByText(`${name} first`,{exact:false})).toHaveCount(0);
 await page.unroute(`**/api/v1/transactions/${secondID}/post`);
 await dialog.getByRole('button',{name:'Confirm',exact:true}).click();
 await expect(dialog).not.toBeVisible();await expect(secondCard).not.toBeVisible();
 const posted=await apiJSON<{status:string}>(page,'GET',`/api/v1/transactions/${secondID}`);expect(posted.status).toBe('posted');
 }finally{await archive(page,first.id);await archive(page,second.id);}
});

test('blocked recurring occurrence can be repaired and explicitly retried',async({page})=>{
 const {csrfToken,currencyID}=await readyForLedger(page);
 const name=`Blocked recurring ${Date.now()}`;
 const replacement=await createCashAccount(page,csrfToken,`${name} replacement`,currencyID);
 // The once-a-minute scheduler sweeps every enabled template, so a tick can
 // land between saving the template and archiving its account (#282). No
 // ordering avoids that window: closure cannot be future-dated and every
 // template save, enabling included, rejects an archived account. Read the
 // occurrence the app actually recorded rather than run-now's count (a tick
 // after the archive blocks it too), and start over on a fresh account if
 // the tick materialized an ordinary draft first.
 let oldAccount!:{id:number;name:string},template!:{id:number};
 for(let attempt=1;;attempt++){
  oldAccount=await createCashAccount(page,csrfToken,`${name} old ${attempt}`,currencyID);
  template=await seedDue(page,name,oldAccount.id,currencyID);
  await apiJSON(page,'POST',`/api/v1/accounts/${oldAccount.id}/close`,await csrfTokenFor(page),{});
  await apiJSON(page,'POST',`/api/v1/accounts/${oldAccount.id}/archive`,await csrfTokenFor(page),{});
  await apiJSON(page,'POST',`/api/v1/recurring/templates/${template.id}/run-now`,await csrfTokenFor(page),{});
  const due=await apiJSON<{items:Array<{template_id:number;status:string;transaction_id:number|null}>}>(page,'GET','/api/v1/recurring/due');
  const item=due.items.find(i=>i.template_id===template.id)!;
  if(item.status==='blocked')break;
  expect(item.status,'only a scheduler tick before the archive may pre-empt the block').toBe('generated');
  await apiJSON(page,'DELETE',`/api/v1/transactions/${item.transaction_id}`,await csrfTokenFor(page),undefined,[204]);
  await archive(page,template.id);
  expect(attempt,'scheduler ticks pre-empted every attempt').toBeLessThan(3);
 }
 try{
 await page.goto('/app/planning/recurring');
 const card=page.getByRole('article',{name,exact:true});
 await expect(card).toContainText('No draft was created');
 await card.getByText('Diagnostic details').click();
 await expect(card.getByRole('button',{name:'Retry',exact:true})).toBeVisible();
 // The row says to fix the template, so it offers that for any block, not only an archived tag.
 await card.getByRole('button',{name:'Edit template',exact:true}).click();
 const editor=page.getByRole('dialog');
 const line=editor.getByRole('combobox',{name:'Account',exact:true}).first();
 await expect(line.locator('option:checked')).toHaveText(`${oldAccount.name} (archived)`);
 await line.selectOption({label:replacement.name});
 await editor.getByRole('button',{name:'Save template',exact:true}).click();
 await expect(editor).not.toBeVisible();
 await card.getByRole('button',{name:'Retry',exact:true}).click();
 await expect(card.getByRole('button',{name:'Post draft',exact:true})).toBeVisible();
 await card.getByRole('button',{name:'Discard draft'}).click();
 await page.getByRole('dialog').getByRole('button',{name:'Confirm',exact:true}).click();
 await expect(card).not.toBeVisible();
 const again=await apiJSON<{generated:number}>(page,'POST',`/api/v1/recurring/templates/${template.id}/run-now`,await csrfTokenFor(page),{});
 expect(again.generated).toBe(0);
 }finally{await archive(page,template.id);}
});

test('changed reconciliation impact stops posting and asks for a new review',async({page})=>{
 const {csrfToken,currencyID}=await readyForLedger(page);
 const name=`Changed impact ${Date.now()}`;
 const account=await createCashAccount(page,csrfToken,name,currencyID);
 const template=await seedDue(page,name,account.id,currencyID);
 try{
 await apiJSON(page,'POST',`/api/v1/recurring/templates/${template.id}/run-now`,await csrfTokenFor(page),{});
 const inbox=await apiJSON<{items:Array<{template_id:number;transaction_id:number}>}>(page,'GET','/api/v1/recurring/due');
 const id=inbox.items.find(i=>i.template_id===template.id)!.transaction_id;
 await page.goto('/app/planning/recurring');
 await page.getByRole('article',{name,exact:true}).getByRole('button',{name:'Post draft',exact:true}).click();
 const dialog=page.getByRole('dialog');
 await expect(dialog.getByRole('heading',{name:'Review before posting'})).toBeVisible();
 // A checkpoint appears after the confirmation was prepared. The UI must
 // refuse the old approval before issuing any mutation.
 await page.route(`**/api/v1/transactions/${id}/post/reconciliation-impact`,route=>route.fulfill({status:200,contentType:'application/json',body:JSON.stringify({affected_checkpoints:[{checkpoint_id:999,account_id:account.id,account_name:account.name,account_code:null,account_system_role:null,account_builtin_key:null,account_starter_key:null,account_currency_code:null,commodity_id:currencyID,commodity_code:'USD',statement_date:'2026-08-31'}]})}));
 await dialog.getByRole('button',{name:'Confirm',exact:true}).click();
 await expect(dialog.getByRole('alert')).toContainText('Reconciliation impacts changed');
 await expect(dialog.getByRole('button',{name:'Confirm',exact:true})).toBeDisabled();
 const draft=await apiJSON<{status:string}>(page,'GET',`/api/v1/transactions/${id}`);expect(draft.status).toBe('draft');
 await dialog.getByRole('button',{name:'Cancel',exact:true}).click();
 await page.getByRole('article',{name,exact:true}).getByRole('button',{name:'Discard draft'}).click();
 await page.getByRole('dialog').getByRole('button',{name:'Confirm',exact:true}).click();
 }finally{await archive(page,template.id);}
});


test('editing a recurring template preserves payee, description and posting details', async ({page}) => {
 const {csrfToken,currencyID}=await readyForLedger(page);
 const name=`Template preservation ${Date.now()}`;
 const account=await createCashAccount(page,csrfToken,name,currencyID);
 const payee=await apiJSON<{id:number;name:string}>(page,'POST','/api/v1/payees',csrfToken,{name:`Payee ${Date.now()}`},[201]);
 const template=await seedDue(page,name,account.id,currencyID,false);
 try {
 await apiJSON(page,'PATCH',`/api/v1/recurring/templates/${template.id}`,csrfToken,{payee_id:payee.id});
 const before=await apiJSON<{postings:unknown[]}>(page,'GET',`/api/v1/recurring/templates/${template.id}`);
 await page.goto('/app/planning/recurring');
 await page.getByRole('button',{name:'Templates',exact:true}).click();
 await page.getByRole('article',{name,exact:true}).getByRole('button',{name:'Edit template'}).click();
 const dialog=page.getByRole('dialog');
 const payeeInput=dialog.getByPlaceholder('Search or enter payee name');
 await expect(payeeInput).toHaveValue(payee.name);
 await payeeInput.focus();
 await expect(dialog.getByRole('option',{name:payee.name,exact:true})).toBeVisible();
 await dialog.getByLabel('Description',{exact:true}).fill(`${name} edited`);
 await payeeInput.fill('Changed payee');
 await expect(payeeInput).toHaveValue('Changed payee');
 await expect(dialog.getByLabel('Description',{exact:true})).toHaveValue(`${name} edited`);
 await payeeInput.fill(payee.name);
 await dialog.getByRole('option',{name:payee.name,exact:true}).click();
 await dialog.getByRole('button',{name:'Save template',exact:true}).click();
 await expect(dialog).not.toBeVisible();
 const after=await apiJSON<{payee_id:number;description:string;postings:unknown[]}>(page,'GET',`/api/v1/recurring/templates/${template.id}`);
 expect(after.payee_id).toBe(payee.id);
 expect(after.description).toBe(`${name} edited`);
 expect(after.postings).toEqual(before.postings);
 } finally { await archive(page,template.id); }
});

// #656: a template keeps a tag it already names after the tag is archived, so
// an unrelated edit does not change what future occurrences carry; the owner
// sees it labelled and removes it explicitly.
test('a template edit keeps an archived tag until the owner removes it',async({page})=>{
 const {csrfToken,currencyID}=await readyForLedger(page);
 const name=`Archived tag template ${Date.now()}`;
 const account=await createCashAccount(page,csrfToken,name,currencyID);
 const tag=await apiJSON<{id:number;name:string}>(page,'POST','/api/v1/tags',csrfToken,{name:`Retired ${Date.now()}`},[201]);
 const template=await seedDue(page,name,account.id,currencyID,false);
 const read=()=>apiJSON<{name:string;tag_ids:number[]}>(page,'GET',`/api/v1/recurring/templates/${template.id}`);
 try {
 await apiJSON(page,'PATCH',`/api/v1/recurring/templates/${template.id}`,csrfToken,{tag_ids:[tag.id]});
 await apiJSON(page,'POST',`/api/v1/tags/${tag.id}/archive`,await csrfTokenFor(page));
 await page.goto('/app/planning/recurring');
 await page.getByRole('button',{name:'Templates',exact:true}).click();
 const edit=async(label:string)=>{
  await page.getByRole('article',{name:label,exact:true}).getByRole('button',{name:'Edit template'}).click();
  return page.getByRole('dialog');
 };
 let dialog=await edit(name);
 const archived=dialog.getByRole('checkbox',{name:`${tag.name} (archived)`,exact:true});
 await expect(archived).toBeChecked();
 await expect(dialog.getByText('new occurrences are blocked until you remove or replace them')).toBeVisible();
 await dialog.getByLabel('Template name').fill(`${name} renamed`);
 await dialog.getByRole('button',{name:'Save template',exact:true}).click();
 await expect(dialog).not.toBeVisible();
 expect(await read()).toMatchObject({name:`${name} renamed`,tag_ids:[tag.id]});

 dialog=await edit(`${name} renamed`);
 await dialog.getByRole('checkbox',{name:`${tag.name} (archived)`,exact:true}).uncheck();
 await dialog.getByRole('button',{name:'Save template',exact:true}).click();
 await expect(dialog).not.toBeVisible();
 expect((await read()).tag_ids).toEqual([]);
 } finally { await archive(page,template.id); }
});

// https://github.com/Rekenraam/rekenraam/issues/79: a template keeps the account
// and category its lines already post to after they are retired. The editor names
// each on its own line only, an unrelated edit saves, and replacing one leaves
// the other alone.
test('[acceptance] a template edit keeps and names a retired account and category until each is replaced',async({page})=>{
 test.setTimeout(120_000);
 await page.setViewportSize({width:390,height:844});
 const {csrfToken,currencyID}=await readyForLedger(page);
 const name=`Retired targets ${Date.now()}`;
 const old=await createCashAccount(page,csrfToken,`${name} old`,currencyID);
 const spare=await createCashAccount(page,csrfToken,`${name} spare`,currencyID);
 const newCategory=(label:string)=>apiJSON<{id:number}>(page,'POST','/api/v1/categories',csrfToken,{name:`${name} ${label}`,category_type:'expense'});
 const rent=await newCategory('rent'),housing=await newCategory('housing');
 // A start after today puts the check past the category's disable day and
 // keeps the scheduler from generating anything meanwhile.
 const template=await apiJSON<{id:number}>(page,'POST','/api/v1/recurring/templates',csrfToken,{
  name,frequency:'monthly',day_of_month:1,starts_on:addDays(await ownerToday(page),40),description:'Before',postings:[
   {account_id:old.id,commodity_id:currencyID,quantity_value:'-125000',quantity_scale:2,memo:'from old'},
   {account_id:rent.id,commodity_id:currencyID,quantity_value:'125000',quantity_scale:2,memo:'rent line'}]},[201]);
 type Saved={description:string;enabled:boolean;postings:Array<{line_key:string;account_id:number;quantity_value:string;memo:string}>};
 const read=()=>apiJSON<Saved>(page,'GET',`/api/v1/recurring/templates/${template.id}`);
 const before=await read();
 try{
 await apiJSON(page,'POST',`/api/v1/accounts/${old.id}/close`,await csrfTokenFor(page),{});
 await apiJSON(page,'POST',`/api/v1/accounts/${old.id}/archive`,await csrfTokenFor(page),{});
 await apiJSON(page,'POST',`/api/v1/categories/${rent.id}/disable`,await csrfTokenFor(page),{});
 await page.goto('/app/planning/recurring?tab=templates');
 const dialog=page.getByRole('dialog');
 const edit=()=>page.getByRole('article',{name,exact:true}).getByRole('button',{name:'Edit template'}).click();
 const save=async()=>{await dialog.getByRole('button',{name:'Save template',exact:true}).click();await expect(dialog).not.toBeVisible();};
 const lines=dialog.getByRole('combobox',{name:'Account',exact:true});
 const oldLabel=`${name} old (archived)`,rentLabel=`${name} rent (archived)`;
 const note=dialog.getByText('New occurrences are blocked until you replace it',{exact:false});

 await edit();
 await expect(lines).toHaveCount(2);
 await expect(lines.nth(0).locator('option:checked')).toHaveText(oldLabel);
 await expect(lines.nth(1).locator('option:checked')).toHaveText(rentLabel);
 // A phone cuts the select's own text off before the status, so it is repeated in full.
 await expect(dialog.getByRole('paragraph',{includeHidden:true}).filter({hasText:oldLabel})).toBeVisible();
 await expect(dialog.getByRole('paragraph',{includeHidden:true}).filter({hasText:rentLabel})).toBeVisible();
 await expect(lines.nth(0).getByRole('option',{name:rentLabel,exact:true})).toHaveCount(0);
 await expect(lines.nth(1).getByRole('option',{name:oldLabel,exact:true})).toHaveCount(0);
 await expect(note).toBeVisible();
 await expectNoAccessibilityViolations(page,'recurring template with retired targets');
 expect(await page.evaluate(()=>document.documentElement.scrollWidth<=window.innerWidth)).toBe(true);
 await dialog.getByLabel('Description',{exact:true}).fill('After');
 await save();
 expect(await read()).toMatchObject({description:'After',enabled:true,postings:before.postings});

 // Replacing the account keeps the retired category, and the note.
 await edit();
 await lines.nth(0).selectOption({label:spare.name});
 await expect(note).toBeVisible();
 await save();
 expect((await read()).postings).toEqual([{...before.postings[0],account_id:spare.id},before.postings[1]]);

 // With nothing retired left, the note goes.
 await edit();
 await lines.nth(1).selectOption(String(housing.id));
 await expect(note).toHaveCount(0);
 await save();
 expect((await read()).postings.map(p=>p.account_id)).toEqual([spare.id,housing.id]);
 }finally{await archive(page,template.id);}
});

test('a template line whose account or category stops allowing postings says so and still saves',async({page})=>{
 const {csrfToken,currencyID}=await readyForLedger(page);
 const name=`Postings off ${Date.now()}`;
 const cash=await createCashAccount(page,csrfToken,`${name} cash`,currencyID);
 const spare=await createCashAccount(page,csrfToken,`${name} spare`,currencyID);
 const rent=await apiJSON<{id:number}>(page,'POST','/api/v1/categories',csrfToken,{name:`${name} rent`,category_type:'expense'});
 const template=await apiJSON<{id:number}>(page,'POST','/api/v1/recurring/templates',csrfToken,{
  name,frequency:'monthly',day_of_month:1,starts_on:addDays(await ownerToday(page),40),description:'Before',postings:[
   {account_id:cash.id,commodity_id:currencyID,quantity_value:'-125000',quantity_scale:2},
   {account_id:rent.id,commodity_id:currencyID,quantity_value:'125000',quantity_scale:2}]},[201]);
 const read=()=>apiJSON<{description:string;postings:Array<{account_id:number}>}>(page,'GET',`/api/v1/recurring/templates/${template.id}`);
 try{
 await page.goto('/app/planning/recurring?tab=templates');
 const dialog=page.getByRole('dialog');
 const editButton=page.getByRole('article',{name,exact:true}).getByRole('button',{name:'Edit template'});
 const save=async()=>{await dialog.getByRole('button',{name:'Save template',exact:true}).click();await expect(dialog).not.toBeVisible();};
 const lines=dialog.getByRole('combobox',{name:'Account',exact:true});
 const cashLabel=`${name} cash (takes no new entries)`,rentLabel=`${name} rent (takes no new entries)`;
 const toSimple=dialog.getByRole('button',{name:'Use simple entry',exact:true});
 // Changed after the page has read its templates and accounts: the editor reads again.
 await expect(editButton).toBeEnabled();
 await apiJSON(page,'PATCH',`/api/v1/accounts/${cash.id}`,await csrfTokenFor(page),{name:cash.name,account_class:'asset',account_kind:'checking',default_commodity_id:currencyID,allows_postings:false});
 await apiJSON(page,'PATCH',`/api/v1/categories/${rent.id}`,await csrfTokenFor(page),{allows_postings:false});

 await editButton.click();
 await expect(lines.nth(0).locator('option:checked')).toHaveText(cashLabel);
 await expect(lines.nth(1).locator('option:checked')).toHaveText(rentLabel);
 // The simple form's account picker cannot show the kept account.
 await expect(toSimple).toHaveCount(0);
 await dialog.getByLabel('Description',{exact:true}).fill('After');
 await save();
 expect(await read()).toMatchObject({description:'After',postings:[{account_id:cash.id},{account_id:rent.id}]});

 // The simple form shows and keeps a category like this.
 await editButton.click();
 await lines.nth(0).selectOption({label:spare.name});
 await toSimple.click();
 await expect(dialog.getByText(rentLabel,{exact:true}).first()).toBeVisible();
 await save();
 expect((await read()).postings.map(p=>p.account_id)).toEqual([spare.id,rent.id]);

 // An archive made while the page is open is named too.
 await expect(editButton).toBeEnabled();
 await apiJSON(page,'POST',`/api/v1/categories/${rent.id}/disable`,await csrfTokenFor(page),{});
 await editButton.click();
 await expect(lines.nth(1).locator('option:checked')).toHaveText(`${name} rent (archived)`);
 }finally{await archive(page,template.id);}
});

// The dialogs that read something first: a button disabled for the read would
// drop focus, and the dialog would have nowhere to return it (bug class 54).
test('recurring dialogs give keyboard focus back to the button that opened them',async({page})=>{
 const {csrfToken,currencyID}=await readyForLedger(page);
 const name=`Focus return ${Date.now()}`;
 const account=await createCashAccount(page,csrfToken,`${name} account`,currencyID);
 const template=await seedDue(page,name,account.id,currencyID,true);
 try{
 await apiJSON(page,'POST',`/api/v1/recurring/templates/${template.id}/run-now`,await csrfTokenFor(page),{});
 const dialog=page.getByRole('dialog');
 const card=page.getByRole('article',{name,exact:true});
 const button=(label:string)=>card.getByRole('button',{name:label,exact:true});
 const openAndClose=async(label:string)=>{
  await expect(button(label)).toBeEnabled();
  await button(label).focus();
  await page.keyboard.press('Enter');
  await expect(dialog).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(dialog).toHaveCount(0);
  await expect.soft(button(label),`${label} has focus again`).toBeFocused();
 };
 await page.goto('/app/planning/recurring');
 await openAndClose('Edit draft');
 await openAndClose('Post draft');
 await card.getByRole('checkbox').check();
 const postSelected=page.getByRole('button',{name:'Post selected drafts',exact:true});
 await postSelected.focus();
 await page.keyboard.press('Enter');
 await expect(dialog).toBeVisible();
 await page.keyboard.press('Escape');
 await expect.soft(postSelected).toBeFocused();

 await page.getByRole('button',{name:'Templates',exact:true}).click();
 await openAndClose('Edit template');
 // Not the opener of the dialog before it.
 await openAndClose('Archive template');
 await openAndClose('Edit template');
 // Saving closes the editor too.
 await page.keyboard.press('Enter');
 await dialog.getByLabel('Description',{exact:true}).fill('Saved');
 await dialog.getByRole('button',{name:'Save template',exact:true}).click();
 await expect(dialog).toHaveCount(0);
 await expect.soft(button('Edit template'),'after a save').toBeFocused();
 }finally{await archive(page,template.id);}
});

test('a draft just edited is posted from the refreshed row, never the one before the edit',async({page})=>{
 const {csrfToken,currencyID}=await readyForLedger(page);
 const name=`Edited then posted ${Date.now()}`;
 const account=await createCashAccount(page,csrfToken,`${name} account`,currencyID);
 const template=await seedDue(page,name,account.id,currencyID,true);
 let release=()=>{};
 try{
 await apiJSON(page,'POST',`/api/v1/recurring/templates/${template.id}/run-now`,await csrfTokenFor(page),{});
 const dialog=page.getByRole('dialog');
 const card=page.getByRole('article',{name,exact:true});
 const post=card.getByRole('button',{name:'Post draft',exact:true});
 await page.goto('/app/planning/recurring');
 await card.getByRole('checkbox').check();
 await card.getByRole('button',{name:'Edit draft',exact:true}).click();
 await dialog.getByLabel('Amount',{exact:true}).nth(0).fill('-25.00');
 await dialog.getByLabel('Amount',{exact:true}).nth(1).fill('25.00');
 // The list answers only when released, so the row still shows the old draft.
 const held=new Promise<void>(resolve=>{release=resolve;});
 await page.route('**/api/v1/recurring/due*',async route=>{await held;await route.continue();});
 await dialog.getByRole('button',{name:'Save transaction',exact:true}).click();
 await expect(dialog).toHaveCount(0);
 await expect(card).toContainText('10.00');
 for(const button of [post,page.getByRole('button',{name:'Post selected drafts',exact:true})]){
  await expect(button).toHaveAttribute('aria-disabled','true');
  await button.focus();
  await page.keyboard.press('Enter');
 }
 await expect(dialog).toHaveCount(0);
 release();
 await expect(card).toContainText('25.00');
 await post.click();
 await expect(dialog).toContainText('25.00');
 await dialog.getByRole('button',{name:'Confirm',exact:true}).click();
 await expect(card).toHaveCount(0);
 }finally{release();await archive(page,template.id);}
});

test('an archived-tag block names the tag, and the repaired template retries the same occurrence (#76)',async({page})=>{
 const {csrfToken,currencyID}=await readyForLedger(page);
 const name=`Archived tag block ${Date.now()}`;
 const account=await createCashAccount(page,csrfToken,name,currencyID);
 const tag=await apiJSON<{id:number;name:string}>(page,'POST','/api/v1/tags',csrfToken,{name:`Paused ${Date.now()}`},[201]);
 // Disabled until the tag is archived, so no scheduler tick can generate a
 // draft first; once enabled, a tick and run-now both record the same block.
 const template=await seedDue(page,name,account.id,currencyID,false);
 type Due={items:Array<{id:number;template_id:number;status:string;block_reason:string|null;blocked_tags:Array<{id:number;name:string}>}>};
 const dueItem=async()=>(await apiJSON<Due>(page,'GET','/api/v1/recurring/due')).items.find(i=>i.template_id===template.id)!;
 try{
 await apiJSON(page,'PATCH',`/api/v1/recurring/templates/${template.id}`,csrfToken,{tag_ids:[tag.id]});
 await apiJSON(page,'POST',`/api/v1/tags/${tag.id}/archive`,await csrfTokenFor(page));
 await apiJSON(page,'PATCH',`/api/v1/recurring/templates/${template.id}`,await csrfTokenFor(page),{enabled:true});
 await apiJSON(page,'POST',`/api/v1/recurring/templates/${template.id}/run-now`,await csrfTokenFor(page),{});
 const blocked=await dueItem();
 expect(blocked).toMatchObject({status:'blocked',block_reason:'archived_tag',blocked_tags:[{id:tag.id,name:tag.name}]});

 await page.goto('/app/planning/recurring');
 const card=page.getByRole('article',{name,exact:true});
 await expect(card).toContainText(`the template named the archived tag ${tag.name}.`);
 await expect(card).toContainText('remove it from the template, then retry this occurrence');
 await expectNoAccessibilityViolations(page,'recurring archived-tag block');
 await card.getByRole('button',{name:'Edit template',exact:true}).click();
 const dialog=page.getByRole('dialog');
 await dialog.getByRole('checkbox',{name:`${tag.name} (archived)`,exact:true}).uncheck();
 await dialog.getByRole('button',{name:'Save template',exact:true}).click();
 await expect(dialog).not.toBeVisible();
 await card.getByRole('button',{name:'Retry',exact:true}).click();
 await expect(card.getByRole('button',{name:'Post draft',exact:true})).toBeVisible();
 await expect(card).not.toContainText('archived tag');
 const generated=await dueItem();
 expect(generated).toMatchObject({id:blocked.id,status:'generated',block_reason:null,blocked_tags:[]});
 const all=(await apiJSON<Due>(page,'GET','/api/v1/recurring/due')).items.filter(i=>i.template_id===template.id);
 expect(all,'one draft for the retried occurrence').toHaveLength(1);
 }finally{await archive(page,template.id);}
});

// PR 121 review: a maximum-length unbroken tag name widened a phone screen to
// 1,716 px, and a tag renamed on the Tags page kept its old name in a Due view
// still cached as fresh. Returning with the clock fixed at the moment Due
// loaded keeps that cache fresh however long the journey took, so only the
// shell's refresh can update the row.
test('an archived-tag reason wraps a maximum-length name on a phone and follows a rename',async({page})=>{
 await page.setViewportSize({width:320,height:768});
 const {csrfToken,currencyID}=await readyForLedger(page);
 const stamp=Date.now();
 const name=`Long tag block ${stamp}`;
 const account=await createCashAccount(page,csrfToken,name,currencyID);
 const longName=`Unbroken${stamp}`.padEnd(120,'x');
 const tag=await apiJSON<{id:number;name:string}>(page,'POST','/api/v1/tags',csrfToken,{name:longName},[201]);
 const template=await seedDue(page,name,account.id,currencyID,false);
 try{
 await apiJSON(page,'PATCH',`/api/v1/recurring/templates/${template.id}`,csrfToken,{tag_ids:[tag.id]});
 await apiJSON(page,'POST',`/api/v1/tags/${tag.id}/archive`,await csrfTokenFor(page));
 await apiJSON(page,'PATCH',`/api/v1/recurring/templates/${template.id}`,await csrfTokenFor(page),{enabled:true});
 await apiJSON(page,'POST',`/api/v1/recurring/templates/${template.id}/run-now`,await csrfTokenFor(page),{});

 await page.goto('/app/planning/recurring');
 const card=page.getByRole('article',{name,exact:true});
 await expect(card).toContainText(`the template named the archived tag ${longName}.`);
 const widths=await page.evaluate(()=>({scroll:document.documentElement.scrollWidth,client:document.documentElement.clientWidth}));
 expect(widths.scroll,'no horizontal page scroll').toBeLessThanOrEqual(widths.client);

 const dueLoadedAt=await page.evaluate(()=>Date.now());
 await page.setViewportSize({width:1280,height:800});
 const sections=page.getByRole('navigation',{name:'Sections',exact:true});
 await sections.getByRole('link',{name:'Ledger',exact:true}).click();
 await page.getByRole('navigation',{name:'Ledger pages',exact:true}).getByRole('link',{name:'Categories'}).click();
 await page.getByRole('navigation',{name:'Category views'}).getByRole('link',{name:'Tags'}).click();
 const main=page.getByRole('main');
 const status=main.getByRole('combobox',{name:'Status'});
 await status.selectOption('all');
 await expect(status).toHaveValue('all');
 await main.getByRole('searchbox',{name:'Search tags'}).fill(`Unbroken${stamp}`);
 const dialog=page.getByRole('dialog');
 await main.getByRole('button',{name:`Restore ${longName}`}).click();
 await dialog.getByRole('button',{name:'Restore',exact:true}).click();
 await expect(dialog).toHaveCount(0);
 await main.getByRole('button',{name:`Rename ${longName}`}).click();
 const renamed=`Renamed ${stamp}`;
 await dialog.getByRole('textbox',{name:'Tag name'}).fill(renamed);
 await dialog.getByRole('button',{name:'Save name'}).click();
 await expect(dialog).toHaveCount(0);

 // Back to the moment Due loaded: its cache is fresh, so without the
 // shell's refresh the row would keep the old name.
 await page.clock.setFixedTime(dueLoadedAt);
 await sections.getByRole('link',{name:'Planning',exact:true}).click();
 await page.getByRole('navigation',{name:'Planning pages',exact:true}).getByRole('link',{name:'Recurring'}).click();
 await expect(card).toContainText(`the template named the archived tag ${renamed}.`);
 }finally{await archive(page,template.id);}
});

// PR 121 review: an archived template's blocked occurrence offered Edit
// template, whose save the server refuses, and with the summary unavailable
// Edit template opened the Skip confirmation instead of the editor.
test('a blocked occurrence offers Edit template only when the template can be saved',async({page})=>{
 const {csrfToken,currencyID}=await readyForLedger(page);
 const stamp=Date.now();
 const name=`Archived template block ${stamp}`;
 const account=await createCashAccount(page,csrfToken,name,currencyID);
 const tag=await apiJSON<{id:number;name:string}>(page,'POST','/api/v1/tags',csrfToken,{name:`Held ${stamp}`},[201]);
 const template=await seedDue(page,name,account.id,currencyID,false);
 await apiJSON(page,'PATCH',`/api/v1/recurring/templates/${template.id}`,csrfToken,{tag_ids:[tag.id]});
 await apiJSON(page,'POST',`/api/v1/tags/${tag.id}/archive`,await csrfTokenFor(page));
 await apiJSON(page,'PATCH',`/api/v1/recurring/templates/${template.id}`,await csrfTokenFor(page),{enabled:true});
 await apiJSON(page,'POST',`/api/v1/recurring/templates/${template.id}/run-now`,await csrfTokenFor(page),{});
 const card=page.getByRole('article',{name,exact:true});
 const editTemplate=card.getByRole('button',{name:'Edit template',exact:true});

 // Without the summary the editor cannot open, so both Edit template buttons wait.
 await page.route('**/api/v1/recurring/summary',route=>route.fulfill({status:503,contentType:'application/json',body:JSON.stringify({error:{code:'RESOURCE_BUSY',message:'busy'}})}));
 await page.goto('/app/planning/recurring');
 await expect(card).toContainText(`the template named the archived tag ${tag.name}.`);
 await expect(editTemplate).toBeDisabled();
 await page.getByRole('button',{name:'Templates',exact:true}).click();
 const templateCard=page.getByRole('article',{name,exact:true});
 await expect(templateCard.getByRole('button',{name:'Edit template',exact:true})).toBeDisabled();
 await page.unroute('**/api/v1/recurring/summary');

 // An archived template cannot be saved or retried: the row points to Skip.
 await archive(page,template.id);
 await page.goto('/app/planning/recurring?tab=templates');
 await page.getByRole('checkbox',{name:'Show archived',exact:true}).check();
 await expect(templateCard).toContainText('Archived template');
 await page.getByRole('button',{name:'Due for review',exact:true}).click();
 await expect(card).toContainText(`the template named the archived tag ${tag.name}. This template is archived, so it can no longer be changed or retried. Skip this occurrence`);
 await expect(card).not.toContainText('retry this occurrence');
 await expect(editTemplate).toHaveCount(0);
 await expect(card.getByRole('button',{name:'Retry',exact:true})).toBeDisabled();
 await card.getByRole('button',{name:'Skip occurrence',exact:true}).click();
 const dialog=page.getByRole('dialog');
 await dialog.getByLabel('Reason for skipping').fill('Template retired');
 await dialog.getByRole('button',{name:'Confirm',exact:true}).click();
 await expect(card).toHaveCount(0);
});

// https://github.com/Rekenraam/rekenraam/issues/113: a schedule preview is a
// read sent as POST, so the shell must not refetch its shared reads after it.
// Attention is the shared read the recurring page keeps active. It also polls:
// TanStack restarts its 30 s interval when an attention fetch finishes, so a
// poll starts at least 30 s after the previous read finished. A read starting
// under 25 s after that is therefore not a poll, and both windows below are
// measured from the last finished read (PR 139 third review). Saving the template is the positive
// control (PR 139 review): the refresh must follow the save's own response
// and arrive before any poll could be due. While attention has no data yet,
// TanStack reuses its pending first fetch instead of starting a refresh, so
// both checks start only once an attention read has answered and none is in
// flight (PR 139 second review).
test('a schedule preview refetches no shared shell reads, and saving the template still does',async({page})=>{
 const attention=(request:Request)=>request.method()==='GET'&&new URL(request.url()).pathname==='/api/v1/attention';
 const templateCreated=(response:Response)=>response.request().method()==='POST'&&new URL(response.url()).pathname==='/api/v1/recurring/templates'&&response.status()===201;
 // Waiting out a slow first read, then a poll, then the save window can
 // outlast the default 30 s.
 test.setTimeout(120_000);
 let armed=false;let finished=0;const refreshes:number[]=[];
 // Events in the order the browser reports them: a request started by the
 // save's middleware is reported after the save's response.
 const events:Array<'attention'|'saved'>=[];
 page.on('request',request=>{
  if(!attention(request))return;
  const now=Date.now();
  if(armed&&now-finished<25_000)refreshes.push(now);
  events.push('attention');
 });
 page.on('response',response=>{if(templateCreated(response))events.push('saved');});
 let inFlight=0;let answered=0;
 page.on('request',request=>{if(attention(request))inFlight++;});
 page.on('requestfailed',request=>{if(attention(request)){inFlight--;finished=Date.now();}});
 page.on('requestfinished',async request=>{
  if(!attention(request))return;
  finished=Date.now();
  if((await request.response())?.ok())answered++;
  inFlight--;
 });
 const attentionSettled=()=>expect.poll(()=>answered>0&&inFlight===0,{message:'attention answered with no read in flight',timeout:20_000}).toBe(true);
 const {csrfToken,currencyID}=await readyForLedger(page);
 const name=`Preview refresh ${Date.now()}`;
 const account=await createCashAccount(page,csrfToken,`${name} account`,currencyID);
 await page.goto('/app/planning/recurring');
 const dialog=await templateForm(page,name,account.name);
 const dates=dialog.getByRole('region',{name:'Next five scheduled dates'});
 const before=await dates.textContent();
 await attentionSettled();
 armed=true;
 const previewed=page.waitForResponse(response=>new URL(response.url()).pathname==='/api/v1/recurring/preview'&&response.ok());
 await dialog.getByRole('combobox',{name:'Frequency',exact:true}).selectOption('weekly');
 await previewed;
 await expect(dates).not.toHaveText(before??'');
 // A refresh would start as the preview resolved, before the new dates
 // render; request events arrive in issue order, so once this later request
 // is seen, any refresh has been recorded.
 const fence=page.waitForRequest(request=>new URL(request.url()).pathname==='/api/v1/health');
 await page.evaluate(()=>fetch('/api/v1/health'));
 await fence;
 expect(refreshes).toEqual([]);
 armed=false;
 // Save within 15 s of a finished attention read (waiting for the next poll
 // if the last read is older), and stop waiting 2 s before the next poll is
 // due, so only the save's own refresh can satisfy the check.
 if(Date.now()-finished>15_000)await page.waitForRequest(attention,{timeout:20_000});
 await attentionSettled();
 const pollDue=finished+30_000;
 const saved=page.waitForResponse(templateCreated);
 await dialog.getByRole('button',{name:'Save template',exact:true}).click();
 await saved;
 await expect.poll(()=>events.includes('saved')&&events.slice(events.indexOf('saved')+1).includes('attention'),
  {message:'attention refetch after the template save',timeout:pollDue-2_000-Date.now()}).toBe(true);
 await expect(dialog).not.toBeVisible();
 const list=await apiJSON<{templates:Array<{id:number;name:string}>}>(page,'GET','/api/v1/recurring/templates');
 await archive(page,list.templates.find(t=>t.name===name)!.id);
});

// https://github.com/Rekenraam/rekenraam/issues/311: a confirmed action disables the button that opened its dialog and often
// removes that button's row, so the page has to choose where focus goes.
// The lists show only this test's rows: the worker's book is shared. The list
// on screen answers last, so its old rows are still there when the refresh ends.
async function onlyRowsNamed(page:Page,prefix:string,shown:'due'|'templates'){
 const answerLast=(list:'due'|'templates')=>new Promise(resolve=>setTimeout(resolve,list===shown?250:0));
 await page.route('**/api/v1/recurring/due*',async route=>{
  const response=await route.fetch();const body=await response.json();await answerLast('due');
  await route.fulfill({response,json:{...body,items:body.items.filter((i:{template_name:string})=>i.template_name.startsWith(prefix))}});
 });
 await page.route(/\/api\/v1\/recurring\/templates(\?.*)?$/,async route=>{
  if(route.request().method()!=='GET')return route.fallback();
  const response=await route.fetch();const body=await response.json();await answerLast('templates');
  await route.fulfill({response,json:{...body,templates:body.templates.filter((t:{name:string})=>t.name.startsWith(prefix))}});
 });
}
async function pressKey(page:Page,button:Locator){
 await expect(button).toBeEnabled();
 await button.focus();
 await page.keyboard.press('Enter');
}
/** Confirms the open dialog from the keyboard: Cancel comes first, then Confirm. */
async function confirmByKeyboard(page:Page){
 const dialog=page.getByRole('dialog');
 await dialog.getByRole('button',{name:'Cancel',exact:true}).focus();
 await page.keyboard.press('Tab');
 await page.keyboard.press('Enter');
}

test('confirming a discard, post or skip moves keyboard focus to a remaining row, then to the view button',async({page})=>{
 const {csrfToken,currencyID}=await readyForLedger(page);
 const name=`Focus after ${Date.now()}`;
 const account=await createCashAccount(page,csrfToken,`${name} account`,currencyID);
 const made:Array<{id:number}>=[];
 type Inbox={items:Array<{template_id:number;transaction_id:number|null}>};
 const generate=async(label:string,accountID:number,beforeRun=async()=>{})=>{
  const template=await seedDue(page,`${name} ${label}`,accountID,currencyID);
  made.push(template);
  await beforeRun();
  await apiJSON(page,'POST',`/api/v1/recurring/templates/${template.id}/run-now`,await csrfTokenFor(page),{});
  return (await apiJSON<Inbox>(page,'GET','/api/v1/recurring/due')).items.find(i=>i.template_id===template.id)!.transaction_id;
 };
 try{
 const draftA=await generate('a',account.id);
 // Row b is blocked: its account is archived before the occurrence is made. The
 // scheduler may tick in between and make a draft (#282): then start over.
 for(let attempt=1;;attempt++){
  const closing=await createCashAccount(page,csrfToken,`${name} closed ${attempt}`,currencyID);
  const draft=await generate('b',closing.id,async()=>{
   for(const step of ['close','archive'])await apiJSON(page,'POST',`/api/v1/accounts/${closing.id}/${step}`,await csrfTokenFor(page),{});
  });
  if(!draft)break;
  expect(attempt,'the scheduler tick won the race repeatedly').toBeLessThan(5);
  await apiJSON(page,'DELETE',`/api/v1/transactions/${draft}`,await csrfTokenFor(page),undefined,[200,204]);
 }
 await generate('c',account.id);
 await generate('d',account.id);
 await onlyRowsNamed(page,name,'due');
 await page.goto('/app/planning/recurring');
 const dialog=page.getByRole('dialog');
 const card=(label:string)=>page.getByRole('article',{name:`${name} ${label}`,exact:true});
 const button=(label:string,action:string)=>card(label).getByRole('button',{name:action,exact:true});
 await expect(page.getByRole('article')).toHaveCount(4);
 await expect(page.getByRole('article').nth(1)).toContainText(`${name} b`);

 // The last row goes: the row before it.
 await pressKey(page,button('d','Discard draft'));
 await confirmByKeyboard(page);
 await expect(card('d')).toHaveCount(0);
 await expect(button('c','Post draft')).toBeFocused();
 await expect(page.getByRole('status').filter({hasText:'Draft discarded'})).toBeVisible();

 // The draft was discarded elsewhere: the action fails and its row goes.
 await pressKey(page,button('a','Discard draft'));
 await expect(dialog).toBeVisible();
 await apiJSON(page,'DELETE',`/api/v1/transactions/${draftA}`,await csrfTokenFor(page),undefined,[200,204]);
 await confirmByKeyboard(page);
 await expect(card('a')).toHaveCount(0);
 await page.keyboard.press('Escape');
 await expect(dialog).toHaveCount(0);
 // The row that takes its place is the blocked one.
 await expect(button('b','Edit template')).toBeFocused();

 await pressKey(page,button('b','Skip occurrence'));
 await dialog.getByLabel('Reason for skipping').fill('Not needed');
 await confirmByKeyboard(page);
 await expect(card('b')).toHaveCount(0);
 await expect(button('c','Post draft')).toBeFocused();

 // The last row on the page.
 await page.keyboard.press('Enter');
 await expect(dialog).toBeVisible();
 await confirmByKeyboard(page);
 await expect(page.getByRole('article')).toHaveCount(0);
 await expect(page.getByRole('button',{name:'Due for review',exact:true})).toBeFocused();
 await expect(page.getByRole('status').filter({hasText:'Posted: 1'})).toBeVisible();
 }finally{await page.unrouteAll({behavior:'ignoreErrors'});for(const t of made)await archive(page,t.id);}
});

test('posting selected drafts keeps keyboard focus on the page, also when it fails part way',async({page})=>{
 const {csrfToken,currencyID}=await readyForLedger(page);
 const name=`Focus bulk ${Date.now()}`;
 const account=await createCashAccount(page,csrfToken,`${name} account`,currencyID);
 const made=[];
 for(const label of ['a','b','c'])made.push(await seedDue(page,`${name} ${label}`,account.id,currencyID));
 try{
 for(const t of made)await apiJSON(page,'POST',`/api/v1/recurring/templates/${t.id}/run-now`,await csrfTokenFor(page),{});
 const inbox=await apiJSON<{items:Array<{template_id:number;transaction_id:number}>}>(page,'GET','/api/v1/recurring/due');
 const secondPost=`**/api/v1/transactions/${inbox.items.find(i=>i.template_id===made[1].id)!.transaction_id}/post`;
 await onlyRowsNamed(page,name,'due');
 await page.goto('/app/planning/recurring');
 const dialog=page.getByRole('dialog');
 const card=(label:string)=>page.getByRole('article',{name:`${name} ${label}`,exact:true});
 const postSelected=page.getByRole('button',{name:'Post selected drafts',exact:true});
 await card('a').getByRole('checkbox').check();
 await card('b').getByRole('checkbox').check();
 await page.route(secondPost,route=>route.fulfill({status:503,contentType:'application/json',body:JSON.stringify({error:{code:'RESOURCE_BUSY',message:'Busy'}})}));
 await pressKey(page,postSelected);
 await expect(dialog).toBeVisible();
 await confirmByKeyboard(page);
 await expect(card('a')).toHaveCount(0);
 await expect(dialog.getByRole('button',{name:'Cancel',exact:true})).toBeEnabled();
 await page.keyboard.press('Escape');
 await expect(dialog).toHaveCount(0);
 await expect(postSelected).toBeFocused();

 // All selected drafts post: nothing is selected, so that button is disabled.
 await page.unroute(secondPost);
 await page.keyboard.press('Enter');
 await expect(dialog).toBeVisible();
 await confirmByKeyboard(page);
 await expect(card('b')).toHaveCount(0);
 await expect(card('c').getByRole('button',{name:'Post draft',exact:true})).toBeFocused();
 }finally{await page.unrouteAll({behavior:'ignoreErrors'});for(const t of made)await archive(page,t.id);}
});

test('archiving a template or skipping one of its dates keeps keyboard focus on the page',async({page})=>{
 const {csrfToken,currencyID}=await readyForLedger(page);
 const name=`Focus archive ${Date.now()}`;
 const account=await createCashAccount(page,csrfToken,`${name} account`,currencyID);
 const made=[];
 for(const label of ['a','b','c'])made.push(await seedDue(page,`${name} ${label}`,account.id,currencyID,false));
 try{
 await onlyRowsNamed(page,name,'templates');
 await page.goto('/app/planning/recurring?tab=templates');
 const dialog=page.getByRole('dialog');
 const cards=page.getByRole('article');
 await expect(cards).toHaveCount(3);
 const button=(index:number,action:string)=>cards.nth(index).getByRole('button',{name:action,exact:true});

 // A skipped date stays listed without its button: the next date's.
 await pressKey(page,button(0,'Scheduled occurrences'));
 const dates=cards.nth(0).getByRole('region',{name:'Scheduled occurrences'}).getByRole('listitem');
 await pressKey(page,dates.nth(1).getByRole('button',{name:'Skip occurrence',exact:true}));
 await dialog.getByLabel('Reason for skipping').fill('Holiday');
 await confirmByKeyboard(page);
 await expect(dates.nth(1)).toContainText('Holiday');
 await expect(dates.nth(2).getByRole('button',{name:'Skip occurrence',exact:true})).toBeFocused();

 await pressKey(page,button(0,'Archive template'));
 await confirmByKeyboard(page);
 await expect(cards).toHaveCount(2);
 await expect(button(0,'Edit template')).toBeFocused();
 await expect(page.getByRole('status').filter({hasText:'Template archived'})).toBeVisible();

 await pressKey(page,button(1,'Archive template'));
 await confirmByKeyboard(page);
 await expect(cards).toHaveCount(1);
 await expect(button(0,'Edit template')).toBeFocused();

 await pressKey(page,button(0,'Archive template'));
 await confirmByKeyboard(page);
 await expect(cards).toHaveCount(0);
 await expect(page.getByRole('button',{name:'Templates',exact:true})).toBeFocused();
 }finally{await page.unrouteAll({behavior:'ignoreErrors'});for(const t of made)await archive(page,t.id);}
});

test('an archived template that stays listed keeps keyboard focus in its row',async({page})=>{
 const {csrfToken,currencyID}=await readyForLedger(page);
 const name=`Focus archived ${Date.now()}`;
 const account=await createCashAccount(page,csrfToken,`${name} account`,currencyID);
 const template=await seedDue(page,name,account.id,currencyID,false);
 await seedDue(page,`${name} other`,account.id,currencyID,false).then(t=>archive(page,t.id));
 try{
 await onlyRowsNamed(page,name,'templates');
 await page.goto('/app/planning/recurring?tab=templates');
 await page.getByRole('checkbox',{name:'Show archived'}).check();
 const card=page.getByRole('article',{name,exact:true});
 await expect(page.getByRole('article')).toHaveCount(2);
 await pressKey(page,card.getByRole('button',{name:'Archive template',exact:true}));
 await confirmByKeyboard(page);
 await expect(card).toContainText('Archived');
 await expect(card.getByRole('button',{name:'Scheduled occurrences',exact:true})).toBeFocused();
 }finally{await page.unrouteAll({behavior:'ignoreErrors'});await archive(page,template.id);}
});

test('recurring buttons that act without a dialog keep keyboard focus',async({page})=>{
 const {csrfToken,currencyID}=await readyForLedger(page);
 const name=`Focus direct ${Date.now()}`;
 const account=await createCashAccount(page,csrfToken,`${name} account`,currencyID);
 const template=await seedDue(page,name,account.id,currencyID);
 try{
 await onlyRowsNamed(page,name,'templates');
 await page.goto('/app/planning/recurring?tab=templates');
 const card=page.getByRole('article',{name,exact:true});
 const button=(action:string)=>card.getByRole('button',{name:action,exact:true});
 const refresh=page.getByRole('button',{name:'Refresh',exact:true});
 await pressKey(page,refresh);
 await expect(refresh).toBeFocused();
 await pressKey(page,button('Pause'));
 await expect(button('Resume')).toBeFocused();
 await page.keyboard.press('Enter');
 await expect(button('Pause')).toBeFocused();
 // This one leaves for the other view.
 await pressKey(page,button('Generate due drafts'));
 await expect(button('Post draft')).toBeFocused();
 }finally{await page.unrouteAll({behavior:'ignoreErrors'});await archive(page,template.id);}
});

/** Answers the due list from copies of this test's one draft, `count` of them, `size` to a page. */
async function copiedDueRows(page:Page,name:string,count:number,size=count){
 await page.route('**/api/v1/recurring/due*',async route=>{
  const url=new URL(route.request().url());
  const from=Number(url.searchParams.get('cursor')??0);
  url.searchParams.delete('cursor');
  const response=await route.fetch({url:url.href});
  const body=await response.json();
  const own=body.items.find((i:{template_name:string})=>i.template_name===name);
  const items=Array.from({length:count},(_,i)=>({...own,id:own.id*1000+i,template_name:`${name} ${i+1}`}));
  await route.fulfill({response,json:{...body,items:items.slice(from,from+size),next_cursor:from+size<count?String(from+size):null}});
 });
}
async function oneDraft(page:Page,name:string){
 const {csrfToken,currencyID}=await readyForLedger(page);
 const account=await createCashAccount(page,csrfToken,`${name} account`,currencyID);
 const template=await seedDue(page,name,account.id,currencyID);
 await apiJSON(page,'POST',`/api/v1/recurring/templates/${template.id}/run-now`,await csrfTokenFor(page),{});
 return template;
}

test('returning focus after a mouse click does not scroll the recurring page back',async({page})=>{
 await page.setViewportSize({width:1000,height:500});
 const name=`Scrolled ${Date.now()}`;
 const template=await oneDraft(page,name);
 let release=()=>{};
 try{
 await copiedDueRows(page,name,8);
 await page.goto('/app/planning/recurring');
 await expect(page.getByRole('article')).toHaveCount(8);
 const refresh=page.getByRole('button',{name:'Refresh',exact:true});
 const held=new Promise<void>(resolve=>{release=resolve;});
 await page.route('**/api/v1/recurring/due*',async route=>{await held;await route.fallback();});
 await refresh.click();
 await expect(refresh).toBeDisabled();
 await page.evaluate(()=>window.scrollTo(0,700));
 const scrolled=await page.evaluate(()=>window.scrollY);
 expect(scrolled).toBeGreaterThan(300);
 release();
 await expect(refresh).toBeFocused();
 expect(await page.evaluate(()=>window.scrollY)).toBe(scrolled);
 }finally{release();await page.unrouteAll({behavior:'ignoreErrors'});await archive(page,template.id);}
});

test('loading more due rows moves keyboard focus to the first new one',async({page})=>{
 const name=`Paged ${Date.now()}`;
 const template=await oneDraft(page,name);
 try{
 await copiedDueRows(page,name,6,2);
 await page.goto('/app/planning/recurring');
 const post=(row:number)=>page.getByRole('article',{name:`${name} ${row}`,exact:true}).getByRole('button',{name:'Post draft',exact:true});
 const more=page.getByRole('button',{name:'Load more',exact:true});
 await pressKey(page,more);
 await expect(post(3)).toBeFocused();
 // The last page takes the button away.
 await pressKey(page,more);
 await expect(more).toHaveCount(0);
 await expect(post(5)).toBeFocused();
 }finally{await page.unrouteAll({behavior:'ignoreErrors'});await archive(page,template.id);}
});

for(const view of ['due','templates'] as const)test(`retrying a ${view} list that failed to load keeps keyboard focus on the page`,async({page})=>{
 test.slow();
 const {csrfToken,currencyID}=await readyForLedger(page);
 const name=`Retry ${view} ${Date.now()}`;
 const account=await createCashAccount(page,csrfToken,`${name} account`,currencyID);
 const template=await seedDue(page,name,account.id,currencyID);
 await apiJSON(page,'POST',`/api/v1/recurring/templates/${template.id}/run-now`,await csrfTokenFor(page),{});
 try{
 await onlyRowsNamed(page,name,view);
 let fail=true;
 await page.route(view==='due'?'**/api/v1/recurring/due*':/\/api\/v1\/recurring\/templates(\?.*)?$/,async route=>{
  if(fail)await route.fulfill({status:503,contentType:'application/json',body:JSON.stringify({error:{code:'RESOURCE_BUSY',message:'Busy'}})});
  else await route.fallback();
 });
 await page.goto(`/app/planning/recurring?tab=${view}`);
 await expect(page.getByText('Recurring entries unavailable')).toBeVisible({timeout:20000});
 const retry=page.getByRole('button',{name:'Refresh',exact:true}).last();
 await pressKey(page,retry);
 // It fails again: the button to try once more.
 await expect(retry).toBeFocused({timeout:20000});
 await expect(page.getByText('Recurring entries unavailable')).toBeVisible();
 fail=false;
 await page.keyboard.press('Enter');
 await expect(page.getByRole('article',{name,exact:true}).getByRole('button',{name:view==='due'?'Post draft':'Edit template',exact:true})).toBeFocused({timeout:20000});
 }finally{await page.unrouteAll({behavior:'ignoreErrors'});await archive(page,template.id);}
});

test('a recurring action that fails keeps keyboard focus in its dialog',async({page})=>{
 const name=`Failed action ${Date.now()}`;
 const template=await oneDraft(page,name);
 try{
 await page.goto('/app/planning/recurring');
 const dialog=page.getByRole('dialog');
 const discard=page.getByRole('article',{name,exact:true}).getByRole('button',{name:'Discard draft',exact:true});
 await page.route('**/api/v1/transactions/*',route=>route.request().method()==='DELETE'
  ?route.fulfill({status:503,contentType:'application/json',body:JSON.stringify({error:{code:'RESOURCE_BUSY',message:'Busy'}})})
  :route.fallback());
 await pressKey(page,discard);
 await confirmByKeyboard(page);
 await expect(dialog.getByRole('alert')).toBeVisible();
 await expect(dialog.getByRole('button',{name:'Cancel',exact:true})).toBeFocused();
 await page.keyboard.press('Enter');
 await expect(dialog).toHaveCount(0);
 await expect(discard).toBeFocused();
 }finally{await page.unrouteAll({behavior:'ignoreErrors'});await archive(page,template.id);}
});

for(const refusal of ['a changed reconciliation','a draft edited elsewhere'] as const)test(`a post refused for ${refusal} keeps keyboard focus in its dialog`,async({page})=>{
 const name=`Refused post ${Date.now()}`;
 const template=await oneDraft(page,name);
 try{
 await page.goto('/app/planning/recurring');
 const dialog=page.getByRole('dialog');
 const post=page.getByRole('article',{name,exact:true}).getByRole('button',{name:'Post draft',exact:true});
 await pressKey(page,post);
 await expect(dialog.getByRole('heading',{name:'Review before posting'})).toBeVisible();
 const code=refusal==='a changed reconciliation'?'RECONCILIATION_IMPACT_STALE':'TRANSACTION_VERSION_STALE';
 await page.route('**/api/v1/transactions/*/post',route=>route.fulfill({status:409,contentType:'application/json',body:JSON.stringify({error:{code,message:'Changed'}})}));
 await confirmByKeyboard(page);
 await expect(dialog.getByRole('alert')).toBeVisible();
 // Confirm stays disabled: the owner has to review again.
 await expect(dialog.getByRole('button',{name:'Confirm',exact:true})).toBeDisabled();
 await expect(dialog.getByRole('button',{name:'Cancel',exact:true})).toBeFocused();
 await page.keyboard.press('Enter');
 await expect(dialog).toHaveCount(0);
 await expect(post).toBeFocused();
 }finally{await page.unrouteAll({behavior:'ignoreErrors'});await archive(page,template.id);}
});

test('a review that cannot open because its draft is gone keeps keyboard focus on the page',async({page})=>{
 const {csrfToken,currencyID}=await readyForLedger(page);
 const name=`Gone draft ${Date.now()}`;
 const account=await createCashAccount(page,csrfToken,`${name} account`,currencyID);
 const made:Array<{id:number}>=[];
 for(const label of ['a','b','c'])made.push(await seedDue(page,`${name} ${label}`,account.id,currencyID));
 try{
 for(const t of made)await apiJSON(page,'POST',`/api/v1/recurring/templates/${t.id}/run-now`,await csrfTokenFor(page),{});
 const inbox=await apiJSON<{items:Array<{template_id:number;transaction_id:number}>}>(page,'GET','/api/v1/recurring/due');
 const discardElsewhere=async(index:number)=>apiJSON(page,'DELETE',`/api/v1/transactions/${inbox.items.find(i=>i.template_id===made[index].id)!.transaction_id}`,await csrfTokenFor(page),undefined,[200,204]);
 await onlyRowsNamed(page,name,'due');
 await page.goto('/app/planning/recurring');
 const card=(label:string)=>page.getByRole('article',{name:`${name} ${label}`,exact:true});
 const post=(label:string)=>card(label).getByRole('button',{name:'Post draft',exact:true});
 await expect(page.getByRole('article')).toHaveCount(3);

 // The read fails, and the refresh after it takes the pressed button's row.
 await discardElsewhere(0);
 await pressKey(page,post('a'));
 await expect(card('a')).toHaveCount(0);
 await expect(page.getByRole('dialog')).toHaveCount(0);
 await expect(post('b')).toBeFocused();

 // Here it takes the only selected row, which disables the pressed button.
 await card('b').getByRole('checkbox').check();
 await discardElsewhere(1);
 await pressKey(page,page.getByRole('button',{name:'Post selected drafts',exact:true}));
 await expect(card('b')).toHaveCount(0);
 await expect(post('c')).toBeFocused();
 }finally{await page.unrouteAll({behavior:'ignoreErrors'});for(const t of made)await archive(page,t.id);}
});

test('a saved draft that is gone from the refreshed list keeps keyboard focus on the page',async({page})=>{
 observePageRequests(page);
 const {csrfToken,currencyID}=await readyForLedger(page);
 const name=`Saved then gone ${Date.now()}`;
 const account=await createCashAccount(page,csrfToken,`${name} account`,currencyID);
 const made:Array<{id:number}>=[];
 for(const label of ['a','b'])made.push(await seedDue(page,`${name} ${label}`,account.id,currencyID));
 try{
 for(const t of made)await apiJSON(page,'POST',`/api/v1/recurring/templates/${t.id}/run-now`,await csrfTokenFor(page),{});
 const inbox=await apiJSON<{items:Array<{template_id:number;transaction_id:number}>}>(page,'GET','/api/v1/recurring/due');
 const draft=`/api/v1/transactions/${inbox.items.find(i=>i.template_id===made[0].id)!.transaction_id}`;
 await onlyRowsNamed(page,name,'due');
 await page.goto('/app/planning/recurring');
 const dialog=page.getByRole('dialog');
 const card=(label:string)=>page.getByRole('article',{name:`${name} ${label}`,exact:true});
 await pressKey(page,card('a').getByRole('button',{name:'Edit draft',exact:true}));
 await expect(dialog).toBeVisible();
 // Opening the editor refreshes the lists too, and that would return focus.
 await waitForPageReady(page);
 // Another tab discards the draft between the save and the refresh after it.
 await page.route(`**${draft}`,async route=>{
  if(route.request().method()!=='PATCH')return route.fallback();
  const response=await route.fetch();
  await apiJSON(page,'DELETE',draft,await csrfTokenFor(page),undefined,[200,204]);
  await route.fulfill({response});
 });
 await pressKey(page,dialog.getByRole('button',{name:'Save transaction',exact:true}));
 await expect(dialog).toHaveCount(0);
 await expect(page.getByRole('status').filter({hasText:'Draft saved'})).toBeVisible();
 await expect(card('a')).toHaveCount(0);
 await expect(card('b').getByRole('button',{name:'Post draft',exact:true})).toBeFocused();
 }finally{await page.unrouteAll({behavior:'ignoreErrors'});for(const t of made)await archive(page,t.id);}
});
