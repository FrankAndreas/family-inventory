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
