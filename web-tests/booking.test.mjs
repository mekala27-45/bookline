// node --test web-tests/booking.test.mjs
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { runInNewContext } from "node:vm";

const html = readFileSync(new URL("../docs/index.html", import.meta.url), "utf8");
const source = html.split("<script>")[1].split("</script>")[0];
const { snapshot, availability, cell, applyExchange, describe } = runInNewContext(
  source + "\n({snapshot,availability,cell,applyExchange,describe})"
);

test("a proposed move keeps Tuesday reserved until an explicit yes", () => {
  for (const count of [0,1,2]) {
    const s = snapshot("move",count);
    assert.equal(availability(s,22,600),"booked");
    assert.equal(availability(s,24,900),"open");
  }
  const s = snapshot("move",2);
  assert.equal(cell(s,24,900),"proposed");
  assert.equal(s.record.day,22);
  assert.equal(s.draft.day,24);
  assert.throws(() => applyExchange(s,{say:"Maybe",write:"move"}),/Confirmation required/);
  assert.equal(availability(s,22,600),"booked");
});

test("lookup and cancellation refer to the moved consultation, then release Thursday", () => {
  const moved = snapshot("move",3);
  const found = snapshot("move",4);
  const cancelled = snapshot("move",5);
  for (const s of [moved,found,cancelled]) {
    assert.equal(describe(s.record),"BK-0001 · Consultation for Priya Nair on Thursday, December 24 at 3:00 PM EST");
    assert.equal(s.record.contact,"priya@example.com");
    assert.ok(s.messages.at(-1).reply.includes(describe(s.record)));
    assert.equal(s.draft.service,"Consultation");
    assert.equal(s.draft.day,24);
    assert.equal(s.draft.time,900);
    assert.equal(cell(s,22,600),"open");
    assert.equal(cell(s,24,600),"open");
  }
  for (const s of [moved,found]) {
    assert.equal(cell(s,24,900),"booked");
    assert.equal(cell(s,24,870),"busy");
    assert.equal(cell(s,24,930),"busy");
  }
  assert.equal(cancelled.record.cancelled,true);
  for (const t of [870,900,930]) assert.equal(cell(cancelled,24,t),"open");
  assert.equal(cell(snapshot("move",0),22,600),"booked");
});

test("conflict preserves contact, clears only the time and books the correction once", () => {
  const conflict = snapshot("conflict",4);
  assert.equal(conflict.draft.contact,"sam@example.com");
  assert.equal(conflict.draft.time,undefined);
  assert.deepEqual(Array.from(conflict.offers),[780,810,870]);
  assert.equal(cell(conflict,22,840),"busy");
  assert.equal(cell(conflict,22,870),"offered");
  assert.equal(cell(snapshot("conflict",5),22,870),"proposed");
  const corrected = snapshot("conflict",6);
  assert.equal(cell(corrected,22,870),"open");
  assert.equal(corrected.record,null);
  const booked = snapshot("conflict",7);
  assert.equal(booked.record.id,"BK-0002");
  assert.equal(cell(booked,22,900),"booked");
  assert.equal(cell(booked,22,840),"busy");
  assert.equal(cell(booked,23,900),"open");
  assert.throws(() => applyExchange(booked,{say:"Yes",write:"book"}),/Confirmation required/);
});

test("hour-long appointments respect overlaps, closing time and timezone confirmation", () => {
  const s = snapshot("slot",7);
  assert.equal(s.record,null);
  assert.equal(cell(s,23,570),"busy");
  assert.equal(cell(s,23,600),"proposed");
  assert.equal(cell(s,23,630),"open");
  assert.equal(cell(s,23,960),"open");
  assert.equal(cell(s,23,990),"closed");
  assert.equal(cell(snapshot("conflict",0),22,990),"open");
  assert.equal(cell(snapshot("move",0),22,990),"closed");
  const done = snapshot("slot",8);
  assert.equal(cell(done,23,600),"booked");
  assert.equal(cell(done,23,630),"busy");
  assert.equal(done.record.service,"Dental cleaning");
  assert.equal(done.record.name,"Priya Nair");
});
