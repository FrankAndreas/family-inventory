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
