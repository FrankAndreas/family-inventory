import { expect, test } from '@playwright/test';
import { PDF, PNG, addFile, call, createThing, login, newPerson, uniqueName } from './helpers';

// A parent adds a coffee machine with everything, finds it, disposes of it and brings the manual back
test('add, find, dispose and restore a manual', async ({ page, request }) => {
    const parent = await newPerson(request);
    const errors = await login(page, parent.name);
    const name = uniqueName('Kaffeemaschine ');
    const photo = { ...PNG, name: `${uniqueName('foto')}.png` };
    const manual = { ...PDF, name: `${uniqueName('anleitung')}.pdf` };

    await page.getByRole('link', { name: 'Add a new thing' }).click();
    await expect(page.getByRole('heading', { name: 'New thing' })).toBeVisible();
    await page.getByLabel('Name', { exact: true }).fill(name);
    await page.getByLabel('Price (CHF)').fill('129.50');
    // The warranty follows the purchase date by 24 months until it is set by hand
    await page.getByLabel('Purchase date').fill('2026-03-15');
    await expect(page.getByLabel('Warranty until')).toHaveValue('2028-03-15');
    await page.getByRole('button', { name: 'Add a detail' }).click();
    await page.getByRole('textbox', { name: 'Label' }).fill('Seriennummer');
    await page.getByRole('textbox', { name: 'Value' }).fill('SN-0042');

    // A photo and a manual: the kind first, then the file; they are uploaded when the thing is saved
    await page.getByLabel('Kind').selectOption('PHOTO');
    await page.getByLabel('Choose a file').setInputFiles(photo);
    await page.getByLabel('Kind').selectOption('MANUAL');
    await page.getByLabel('Choose a file').setInputFiles(manual);
    await expect(page.getByText(`${photo.name} · Photos`)).toBeVisible();
    await expect(page.getByText(`${manual.name} · Manuals`)).toBeVisible();
    await page.getByRole('button', { name: 'Save' }).click();

    await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible();
    await expect(page.getByText(/129[.’']50/)).toBeVisible();
    await expect(page.getByText('Seriennummer')).toBeVisible();
    await expect(page.getByText('SN-0042')).toBeVisible();
    await expect(page.getByRole('button', { name: `Download ${manual.name}` })).toBeVisible();
    await expect(page.getByRole('button', { name: `Download ${photo.name.replace(/\.png$/, '.jpg')}` })).toBeVisible();

    // Found by a part of the name, in any case
    await page.getByRole('link', { name: 'Home' }).first().click();
    await page.getByRole('searchbox', { name: 'Search things' }).fill('kaffee');
    await page.getByRole('button', { name: 'Search', exact: true }).click();
    await page.getByRole('link', { name: new RegExp(name) }).click();

    // Disposing of it, with its manuals and photos
    await page.getByRole('button', { name: 'Dispose' }).click();
    const dialog = page.getByRole('dialog');
    await dialog.getByLabel('Delete manuals and photos').check();
    await dialog.getByRole('button', { name: 'Dispose' }).click();
    await expect(page.getByText(/Disposed of on/)).toBeVisible();
    await expect(page.getByRole('button', { name: `Download ${manual.name}` })).toHaveCount(0);

    // The manual comes back from the bin
    await page.getByRole('link', { name: 'Bin' }).first().click();
    await page.getByRole('button', { name: `Restore ${manual.name}` }).click();
    await expect(page.getByRole('button', { name: `Restore ${manual.name}` })).toHaveCount(0);
    await page.goto('/sachen?disposed=all');
    await page.getByRole('link', { name: new RegExp(name) }).click();
    await expect(page.getByRole('button', { name: `Download ${manual.name}` })).toBeVisible();
    await expect(page.getByRole('button', { name: `Download ${photo.name.replace(/\.png$/, '.jpg')}` })).toHaveCount(0);

    // Disposed of by mistake: brought back, it is on the start page again
    await expect(page.getByText('Photos and manuals deleted on disposal stay 30 days in the bin.')).toBeVisible();
    await page.getByRole('button', { name: 'Bring back' }).click();
    await expect(page.getByText(/Disposed of on/)).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Dispose' })).toBeVisible();
    await page.getByRole('link', { name: 'Home' }).first().click();
    const recent = page.getByRole('region', { name: 'Recently added' });
    await expect(recent.getByRole('link', { name: new RegExp(name) })).toBeVisible();
    expect(errors).toEqual([]);
});

// Changing the cover photo's kind on the edit page, then saving: the cover is gone, the save works
test('a cover photo that becomes another kind can be saved', async ({ page, request }) => {
    const parent = await newPerson(request);
    const thing = await createThing(request, parent, { name: uniqueName('Lampe ') });
    const photo = await addFile(request, parent, thing.id, 'PHOTO', { ...PNG, name: `${uniqueName('foto')}.png` });
    await call(request, parent, 'PATCH', `/things/${thing.id}`, { cover_id: photo.id });

    const errors = await login(page, parent.name);
    await page.goto(`/sachen/${thing.id}/bearbeiten`);
    await expect(page.getByText('Cover photo', { exact: true })).toBeVisible();
    await page.getByLabel('Kind').first().selectOption('OTHER');
    await expect(page.getByText('Cover photo', { exact: true })).toHaveCount(0);
    await page.getByLabel('Place').fill('Wohnzimmer');
    await page.getByRole('button', { name: 'Save' }).click();
    await expect(page.getByRole('heading', { name: thing.name, level: 1 })).toBeVisible();
    await expect(page.getByText('Wohnzimmer')).toBeVisible();
    expect((await call(request, parent, 'GET', `/things/${thing.id}`)).cover_id).toBeNull();
    expect(errors).toEqual([]);
});

// A PDF picked while the kind says "Photos" goes in as a manual
test('a PDF is added as a manual, not a photo', async ({ page, request }) => {
    const parent = await newPerson(request);
    const thing = await createThing(request, parent, { name: uniqueName('Drucker ') });
    const errors = await login(page, parent.name);
    await page.goto(`/sachen/${thing.id}/bearbeiten`);
    const manual = { ...PDF, name: `${uniqueName('anleitung')}.pdf` };
    await expect(page.getByLabel('Kind')).toHaveValue('PHOTO');
    await page.getByLabel('Choose a file').setInputFiles(manual);
    await expect(page.getByText(manual.name)).toBeVisible();
    const kinds = (await call(request, parent, 'GET', `/things/${thing.id}`)).attachments.map((a: { kind: string }) => a.kind);
    expect(kinds).toEqual(['MANUAL']);
    expect(errors).toEqual([]);
});
