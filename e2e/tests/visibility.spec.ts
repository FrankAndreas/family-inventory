import { expect, test } from '@playwright/test';
import { PDF, PNG, addFile, call, createThing, login, newPerson, uniqueName, API } from './helpers';

// A gift from the parents to a child: the child sees it, but neither the price nor the receipt
test('a child sees a gift without price and receipt, adds a manual and hides it from the parents', async ({ page, request }) => {
    const parent = await newPerson(request, 'PARENT');
    const child = await newPerson(request, 'CHILD');
    const me = await call(request, child, 'GET', '/me');
    const name = uniqueName('Velo ');
    const gift = await createThing(request, parent, { name, owner_id: me.id, price_cents: 34900 });
    await addFile(request, parent, gift.id, 'RECEIPT', { ...PNG, name: 'quittung.png' });

    const errors = await login(page, child.name);
    await page.goto(`/sachen/${gift.id}`);
    await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible();
    await expect(page.getByText('Price', { exact: true })).toHaveCount(0);
    await expect(page.getByText('349')).toHaveCount(0);
    await expect(page.getByText('1 receipt for parents only')).toBeVisible();
    await expect(page.getByRole('button', { name: /quittung/ })).toHaveCount(0);

    // A manual of their own, uploaded at once; then the thing is only theirs
    const manual = { ...PDF, name: `${uniqueName('anleitung')}.pdf` };
    await page.getByRole('link', { name: 'Edit' }).click();
    await expect(page.getByText("You cannot see or change this thing's price.")).toBeVisible();
    await page.getByLabel('Kind').selectOption('MANUAL');
    await page.getByLabel('Choose a file').setInputFiles(manual);
    await expect(page.getByText(manual.name)).toBeVisible();
    await page.getByLabel('Visible to').selectOption('ONLY_ME');
    await page.getByRole('button', { name: 'Save' }).click();
    await expect(page.getByText('Owner only')).toBeVisible();
    await expect(page.getByRole('button', { name: `Download ${manual.name}` })).toBeVisible();
    expect(errors).toEqual([]);

    // The parent no longer finds it: not in the list, and the thing itself is "not found", never "forbidden"
    await login(page, parent.name);
    await page.goto(`/sachen?q=${encodeURIComponent(name)}`);
    await expect(page.getByText('No thing found.')).toBeVisible();
    const direct = await request.get(`${API}/things/${gift.id}`, { headers: { Authorization: `Bearer ${parent.token}` } });
    expect(direct.status()).toBe(404);

    // The price did not get lost on the way: it only shows to whoever may see it
    const again = await call(request, child, 'GET', `/things/${gift.id}`);
    expect(again.price_cents).toBeNull();
});

// A child adds things of their own through the page: with a price, and one whose price comes later
test('a child adds their own things and enters a price later', async ({ page, request }) => {
    const child = await newPerson(request, 'CHILD');
    const errors = await login(page, child.name);

    const name = uniqueName('Skateboard ');
    await page.getByRole('link', { name: 'Add a new thing' }).click();
    await expect(page.getByRole('heading', { name: 'New thing' })).toBeVisible();
    await expect(page.getByLabel('Price and receipts visible to everyone')).toHaveCount(0);
    await page.getByLabel('Name', { exact: true }).fill(name);
    await page.getByLabel('Price (CHF)').fill('79.90');
    await page.getByRole('button', { name: 'Save' }).click();
    await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible();
    await expect(page.getByText(/79[.’']90/)).toBeVisible();

    // Without a price first; the price is still theirs to enter
    const later = uniqueName('Gitarre ');
    await page.getByRole('link', { name: 'Home' }).first().click();
    await page.getByRole('link', { name: 'Add a new thing' }).click();
    await page.getByLabel('Name', { exact: true }).fill(later);
    await page.getByRole('button', { name: 'Save' }).click();
    await expect(page.getByRole('heading', { name: later, level: 1 })).toBeVisible();
    await page.getByRole('link', { name: 'Edit' }).click();
    await page.getByLabel('Price (CHF)').fill('149');
    await page.getByRole('button', { name: 'Save' }).click();
    await expect(page.getByRole('heading', { name: later, level: 1 })).toBeVisible();
    await expect(page.getByText(/149[.’']00/)).toBeVisible();
    expect(errors).toEqual([]);
});

// A parent hiding a child's thing as "owner only" is told beforehand, and lands on the list (the page is gone for them)
test('a parent making a child\'s thing owner only is warned and sent to the list', async ({ page, request }) => {
    const parent = await newPerson(request, 'PARENT');
    const child = await newPerson(request, 'CHILD');
    const me = await call(request, child, 'GET', '/me');
    const thing = await createThing(request, parent, { name: uniqueName('Puppe '), owner_id: me.id });

    const errors = await login(page, parent.name);
    await page.goto(`/sachen/${thing.id}/bearbeiten`);
    const warning = 'You will no longer see this thing afterwards: only its owner does.';
    await expect(page.getByText(warning)).toHaveCount(0);
    await page.getByRole('combobox', { name: /^Visible to/ }).selectOption('ONLY_ME');
    await expect(page.getByText(warning)).toBeVisible();
    await page.getByRole('button', { name: 'Save' }).click();
    await expect(page).toHaveURL(/\/sachen$/);
    await expect(page.getByRole('heading', { name: 'Things', level: 1 })).toBeVisible();
    expect(errors).toEqual([]);
});

// Issue #2: a new "Owner only" thing for someone else, with files picked in the same step. Before, the thing was
// made first, the parent no longer saw it, and every upload was lost without a word
test('a parent adds an owner-only thing for a child with a manual, and the manual is there', async ({ page, request }) => {
    const parent = await newPerson(request, 'PARENT');
    const child = await newPerson(request, 'CHILD');
    const me = await call(request, child, 'GET', '/me');
    const name = uniqueName('Tagebuch ');
    const manual = { ...PDF, name: `${uniqueName('anleitung')}.pdf` };

    const errors = await login(page, parent.name);
    await page.getByRole('link', { name: 'Add a new thing' }).click();
    await page.getByLabel('Name', { exact: true }).fill(name);
    await page.getByRole('combobox', { name: 'Owner' }).selectOption(String(me.id));
    await page.getByRole('combobox', { name: /^Visible to/ }).selectOption('ONLY_ME');
    await page.getByLabel('Kind').selectOption('MANUAL');
    await page.getByLabel('Choose a file').setInputFiles(manual);
    await page.getByRole('button', { name: 'Save' }).click();
    await expect(page).toHaveURL(/\/sachen$/);
    expect(errors).toEqual([]);

    // Only the child sees it, with the manual
    const mine = await call(request, child, 'GET', `/things?q=${encodeURIComponent(name)}`);
    const items = mine.items ?? mine;
    expect(items).toHaveLength(1);
    const thing = await call(request, child, 'GET', `/things/${items[0].id}`);
    expect(thing.visibility).toBe('ONLY_ME');
    expect(thing.attachments.map((a: { name?: string; filename?: string }) => a.filename ?? a.name)).toEqual([manual.name]);
    const theirs = await call(request, parent, 'GET', `/things?q=${encodeURIComponent(name)}`);
    expect(theirs.items ?? theirs).toHaveLength(0);
});
