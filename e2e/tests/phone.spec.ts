import { expect, test } from '@playwright/test';
import { createThing, login, newPerson } from './helpers';

// Nothing is wider than the screen
const sideways = () => document.documentElement.scrollWidth - document.documentElement.clientWidth;

test('the start page and the add form fit the phone', async ({ page, request }) => {
    const parent = await newPerson(request);
    await createThing(request, parent, { name: 'Kaffeemaschine mit einem ziemlich langen Namen vom Grosi', manufacturer: 'Beispiel AG' });
    const errors = await login(page, parent.name);
    await expect(page.getByRole('heading', { name: 'Recently added' })).toBeVisible();
    expect(await page.evaluate(sideways)).toBeLessThanOrEqual(0);

    await page.getByRole('link', { name: 'Add a new thing' }).click();
    await expect(page.getByRole('heading', { name: 'New thing' })).toBeVisible();
    expect(await page.evaluate(sideways)).toBeLessThanOrEqual(0);
    const save = await page.getByRole('button', { name: 'Save' }).boundingBox();
    expect(save!.x + save!.width).toBeLessThanOrEqual(page.viewportSize()!.width);
    expect(errors).toEqual([]);
});
