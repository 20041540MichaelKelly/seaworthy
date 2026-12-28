// SPDX-License-Identifier: MIT

package kind

import "testing"

func TestFile(t *testing.T) {
	for _, c := range [][3]string{
		{"src/ui/Price.tsx", "export const Price = () => <b/>", Screen},
		{"public/style.css", "", Screen},
		{"src/useCart.ts", "import { useState } from 'react';", Screen},
		{"public/app.js", "document.getElementById('x')", Screen},
		{"app/api/orders/route.ts", "export async function POST() {}", Server},
		{"server.mjs", "import { createServer } from 'node:http';", Server},
		{"app/orders.tsx", "import { PrismaClient } from '@prisma/client';", Server}, // a page that reads the database runs on a server
		{"cmd/api/main.go", "package main", Server},
		{"app/views.py", "from django.http import HttpResponse", Server},
		{"prisma/schema.prisma", "", Data},
		{"db/migrations/001_init.js", "", Data},
		{"k8s/web.yaml", "apiVersion: apps/v1\nkind: Deployment", Cluster},
		{"config/labels.yaml", "a: 1", Shared},
		{"infra/main.tf", "", Deploy},
		{"Dockerfile", "", Deploy},
		{".github/workflows/ci.yml", "", Deploy},
		{"web/package.json", "{}", Packages},
		{"src/lib/pricing.ts", "export const a = 1;", Shared},
		{"tools/.dependency-cruiser.cjs", "module.exports = { ui: ['svelte'] }", Shared},
		{"vite.config.ts", "import { svelte } from '@sveltejs/vite-plugin-svelte'; const x = ['svelte'];", Shared},
		{"README.md", "", Prose},
	} {
		if got := File(c[0], c[1], false); got != c[2] {
			t.Errorf("%s: %s, want %s", c[0], got, c[2])
		}
	}
	if File("src/a.test.ts", "", true) != Tests {
		t.Error("a test is not a test")
	}
}

func TestName(t *testing.T) {
	f := func(as ...string) map[string][]string {
		m := map[string][]string{}
		for _, a := range as {
			m[a] = append(m[a], "x")
		}
		return m
	}
	for want, k := range map[string]Kind{
		"frontend":                   {Files: f(Screen, Tests)},
		"backend":                    {Files: f(Data)},
		"full stack":                 {Files: f(Screen, Server)},
		"infrastructure":             {Files: f(Cluster, Packages)},
		"backend and infrastructure": {Files: f(Server, Deploy)},
		"shared code":                {Files: f(Shared)},
		"package":                    {Files: f(Packages)},
		"tests only":                 {Files: f(Tests)},
		"documents only":             {Files: f(Prose)},
		"nothing changed":            {},
	} {
		if k.Name() != want {
			t.Errorf("%v: %q, want %q", k.Files, k.Name(), want)
		}
	}
	k := Kind{Files: f(Shared), Reach: map[string]string{Screen: "src/ui/Price.tsx", Server: "src/api/order.ts"}}
	if k.Name() != "full stack" || k.Say() != "1 shared file, used by Price.tsx and order.ts" {
		t.Errorf("%q, %q", k.Name(), k.Say())
	}
}
