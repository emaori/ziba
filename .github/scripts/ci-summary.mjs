import { readFileSync } from 'node:fs';

const { jobs } = JSON.parse(readFileSync(process.argv[2], 'utf8'));
const finished = jobs.filter(job => job.completed_at && job.started_at);
if (!finished.length) throw new Error('no completed CI jobs to measure');
console.log('## CI timing\n\n| Check | Seconds (including setup) | Result |\n| --- | ---: | --- |');
for (const job of finished) {
  const seconds = (Date.parse(job.completed_at) - Date.parse(job.started_at)) / 1000;
  console.log(`| ${job.name} | ${seconds} | ${job.conclusion} |`);
}
const start = Math.min(...jobs.filter(job => job.started_at).map(job => Date.parse(job.started_at)));
const seconds = Math.ceil((Date.now() - start) / 1000);
console.log(`\nObserved feedback window: **${seconds}s** from first job start to this summary (includes setup and downstream queue waits; excludes the initial queue). Target: 300s.`);
if (seconds > 300) console.log('\nThe five-minute target was exceeded. Retain all checks; use these timings to identify the slowest job and compare warm-cache runs.');
