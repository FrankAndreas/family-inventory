import { expect, test } from '@playwright/test';
import { login, newPerson } from './helpers';

// The stand-in budget (fake-budget.mjs) has one booking with a bike and a discount, and a receipt
test('take a booking line over as a thing', async ({ page, request }) => {
    const parent = await newPerson(request);
    const errors = await login(page, parent.name);

    await page.goto('/neu?budget_transaction=t-velo');
    await expect(page.getByRole('heading', { name: 'Take over from the budget' })).toBeVisible();
    await expect(page.getByRole('checkbox', { name: /Rabatt/ })).toHaveCount(0);
    await page.getByRole('checkbox', { name: /Kinder-Velo/ }).check();
    await page.getByRole('button', { name: 'Create things' }).click();

    // The parent sees the price and the receipt of the booking
    await expect(page.getByRole('heading', { name: 'Kinder-Velo', level: 1 })).toBeVisible();
    await expect(page.getByText(/349[.’']00/)).toBeVisible();
    await expect(page.getByRole('button', { name: 'Download beleg-velo.pdf' })).toBeVisible();

    // The same booking again: the thing is shown as already there
    await page.goto('/neu?budget_transaction=t-velo');
    await expect(page.getByText('Already in the inventory')).toBeVisible();
    await expect(page.getByRole('link', { name: 'Kinder-Velo' })).toBeVisible();
    expect(errors).toEqual([]);
});

test('budget link from the thing', async ({ page, request }) => {
    const parent = await newPerson(request);
    await login(page, parent.name);

    await page.goto('/neu?budget_transaction=t-velo');
    await page.getByRole('checkbox', { name: /Kinder-Velo/ }).check();
    await page.getByRole('button', { name: 'Create things' }).click();
    await expect(page.getByRole('heading', { name: 'Kinder-Velo', level: 1 })).toBeVisible();

    await expect(page.getByRole('link', { name: /Booking in the budget/ })).toHaveAttribute('href', 'http://localhost:8141/?booking=t-velo');
});

// The budget's "view in inventory (n)" counts disposed things, so the list it opens shows them
test('the list of a booking shows its disposed things', async ({ page, request }) => {
    const parent = await newPerson(request);
    await login(page, parent.name);

    await page.goto('/neu?budget_transaction=t-velo');
    await page.getByRole('checkbox', { name: /Kinder-Velo/ }).check();
    await page.getByRole('button', { name: 'Create things' }).click();
    await expect(page.getByRole('heading', { name: 'Kinder-Velo', level: 1 })).toBeVisible();
    const mine = page.url();
    // Other tests made things of the same booking: count them, don't assume one
    const count = async (path: string) => {
        await page.goto(path);
        const text = await page.getByRole('status').filter({ hasText: /\d/ }).textContent();
        return Number(text?.match(/\d+/)?.[0]);
    };
    const all = await count('/sachen?budget_transaction=t-velo');
    const current = await count('/sachen?budget_transaction=t-velo&disposed=false');
    await page.goto(mine);
    await page.getByRole('button', { name: 'Dispose' }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Dispose' }).click();
    // The dialog closes once it is saved
    await expect(page.getByRole('dialog')).toHaveCount(0);
    await expect(page.getByText(/Disposed of on/)).toBeVisible();

    // The booking's list still shows it; with the filter set to "not disposed" it is gone
    expect(await count('/sachen?budget_transaction=t-velo')).toBe(all);
    expect(await count('/sachen?budget_transaction=t-velo&disposed=false')).toBe(current - 1);
});
