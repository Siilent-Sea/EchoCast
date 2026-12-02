import {defineConfig,devices} from '@playwright/test'
import {resolve} from 'node:path'

const scratch=resolve(import.meta.dirname,'../.smoke-m3-e2e')
export default defineConfig({
 testDir:'./e2e',
 outputDir:resolve(scratch,'results'),
 reporter:'list',
 timeout:90_000,
 expect:{timeout:15_000},
 workers:2,
 fullyParallel:true,
 retries:0,
 use:{headless:true,viewport:{width:1440,height:900},trace:'retain-on-failure'},
 projects:[
  {name:'chromium',use:{browserName:'chromium'}},
  {name:'firefox',use:{browserName:'firefox'}},
  {name:'webkit',use:{browserName:'webkit'}},
  {name:'mobile-chromium',testMatch:'**/mobile.spec.ts',use:{...devices['Pixel 7'],viewport:{width:390,height:844}}},
 ],
})
