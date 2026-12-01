// Regression checks use simulated action results; no command is sent to a phone.
const assert = require('node:assert/strict');
const path = require('node:path');
const vm = require('node:vm');
const {buildSync} = require('esbuild');

const root = path.resolve(__dirname, '..');
const bundle = buildSync({
    stdin: {
        contents: `export {getActionErrorGuidance} from './src/actions/actionErrors';
            export {useActionTaskStore} from './src/store/actionTaskStore';
            export {useLanguageStore} from './src/i18n';`,
        resolveDir: root,
        loader: 'ts',
    },
    bundle: true,
    write: false,
    platform: 'node',
    format: 'cjs',
    logLevel: 'silent',
    define: {'process.env.NODE_ENV': '"production"'},
}).outputFiles[0].text;

const storage = new Map([['language_mode', 'zh-CN']]);
const context = {
    module: {exports: {}}, exports: {}, console, setTimeout, clearTimeout,
    navigator: {languages: ['zh-CN'], language: 'zh-CN'},
    document: {documentElement: {lang: ''}},
    localStorage: {getItem: key => storage.get(key) ?? null, setItem: (key, value) => storage.set(key, value)},
    window: {addEventListener() {}, runtime: {EventsOnMultiple() {}}},
};
vm.runInNewContext(bundle, context);
const {getActionErrorGuidance, useActionTaskStore, useLanguageStore} = context.module.exports;

const exception = "Exception occurred while executing 'clear':\njava.lang.SecurityException: PID 16405 does not have permission android.permission.CLEAR_APP_USER_DATA to clear data of package com.baidu.input_oppo";
const task = Object.freeze({action: 'clear-data', status: 'error', error: exception, output: exception});

(async () => {
    const guidance = getActionErrorGuidance(task);
    assert.ok(guidance, 'The reported permission exception needs friendly guidance');
    assert.equal(guidance.summary, '手机系统未允许通过 ADB 清除该应用的数据。');
    assert.ok(guidance.title.includes('失败'));
    assert.ok(guidance.description.includes('设置'));
    assert.ok(!/java\.lang|PID|CLEAR_APP_USER_DATA/.test(JSON.stringify(guidance)), 'Main guidance must avoid raw technical details');

    const restart = getActionErrorGuidance({...task, action: 'clear-restart-app'});
    assert.ok(restart && restart.description.includes('未继续重启'), 'Explain that restart was not attempted after clearing failed');

    for (const unrelated of [
        {...task, action: 'uninstall-app'},
        {...task, status: 'canceled'},
        {...task, status: 'success'},
        {...task, error: 'device offline', output: ''},
        {...task, error: 'java.lang.SecurityException: Permission Denial', output: ''},
        {...task, error: exception.replace('android.permission.CLEAR_APP_USER_DATA', 'android.permission.WRITE_SECURE_SETTINGS'), output: ''},
        {...task, error: exception.replace('does not have permission', 'has permission'), output: ''},
        {...task, error: '', output: ''},
    ]) {
        assert.equal(getActionErrorGuidance(unrelated), undefined, `Unrelated result must remain unchanged: ${JSON.stringify(unrelated)}`);
    }
    assert.equal(task.error, exception, 'Keep the original error for details, copying and export');
    assert.equal(task.output, exception, 'Keep the original output');

    await useLanguageStore.getState().setMode('en');
    for (const action of ['clear-data', 'clear-restart-app']) {
        const translated = getActionErrorGuidance({...task, action});
        assert.ok(translated);
        assert.ok(!/[\u3400-\u9fff]/u.test(JSON.stringify(translated)), 'English guidance must be fully translated');
        assert.notEqual(translated.summary, guidance.summary);
    }
    await useLanguageStore.getState().setMode('zh-CN');
    assert.equal(getActionErrorGuidance(task).summary, guidance.summary, 'Existing task guidance follows language changes');

    const store = useActionTaskStore.getState();
    store.addTask({id: 'original', action: 'clear-data', label: '清除数据', icon: 'fa-trash-alt', kind: 'instant',
        deviceId: '3B6F5PE7KFB5M797', deviceName: 'Original phone', packageName: 'com.baidu.input_oppo'});
    store.finishTask('original', {cmd: 'adb -s 3B6F5PE7KFB5M797 shell pm clear com.baidu.input_oppo', res: exception, error: exception});
    store.addTask({id: 'another', action: 'clear-data', label: '清除数据', icon: 'fa-trash-alt', kind: 'instant',
        deviceId: 'different-phone', deviceName: 'Different phone', packageName: 'com.example.other'});
    const original = useActionTaskStore.getState().tasks.find(item => item.id === 'original');
    assert.equal(original.deviceId, '3B6F5PE7KFB5M797');
    assert.equal(original.packageName, 'com.baidu.input_oppo');
    assert.equal(original.error, exception);
    assert.equal(original.output, exception);
    assert.equal(original.status, 'error');
    assert.equal(getActionErrorGuidance(original).summary, guidance.summary);

    console.log('Action errors: permission guidance, unrelated failures, cancellation, locales, raw details, and original device snapshot passed.');
})().catch(error => {console.error(error); process.exitCode = 1;});
