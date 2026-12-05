package main

import (
	"fmt"
	"sort"
)

// Since App Store Connect API 4.4.1, the localized text of in-app purchases, subscriptions
// and subscription groups lives on versions: a version is a draft that goes to App Review as
// one unit. The parent product keeps its product ID, type, prices and review note. A version
// is open for edits only in PREPARE_FOR_SUBMISSION; to change text after that, you create a
// new version, which starts as a copy of the product's current text.
//
// App Bird reads the newest version, edits it while it's a draft, and otherwise starts a new
// draft. It never adds a version to a review submission: the draft goes to App Review when
// you submit it in App Store Connect.

// metaKind says where one kind of product keeps its versions and their localizations.
type metaKind struct {
	parentType   string // inAppPurchases
	versionsPath string // list path for a product's versions; %s is the product ID
	versionType  string // inAppPurchaseVersions
	versionRel   string // the version's relationship to its product
	locType      string // inAppPurchaseLocalizations, created and patched under /v2
}

var (
	inAppPurchaseMeta = metaKind{"inAppPurchases", "/v2/inAppPurchases/%s/versions", "inAppPurchaseVersions",
		"inAppPurchase", "inAppPurchaseLocalizations"}
	subscriptionMeta = metaKind{"subscriptions", "/v1/subscriptions/%s/versions", "subscriptionVersions",
		"subscription", "subscriptionLocalizations"}
	subscriptionGroupMeta = metaKind{"subscriptionGroups", "/v1/subscriptionGroups/%s/versions", "subscriptionGroupVersions",
		"subscriptionGroup", "subscriptionGroupLocalizations"}
)

// versionNumber is a version's sequence number. Apple numbers versions 1, 2, 3, ...
func versionNumber(v *Resource) float64 {
	n, _ := v.Attributes["version"].(float64)
	return n
}

// fetchMeta reads a product's newest version and that version's localizations by locale.
// The version is nil when the product has none yet.
func fetchMeta(c *Client, k metaKind, parentID string) (*Resource, map[string]*Resource, error) {
	versions, err := c.List(fmt.Sprintf(k.versionsPath, parentID), nil)
	if err != nil {
		return nil, nil, err
	}
	if len(versions) == 0 {
		return nil, map[string]*Resource{}, nil
	}
	sort.SliceStable(versions, func(i, j int) bool { return versionNumber(versions[i]) < versionNumber(versions[j]) })
	newest := versions[len(versions)-1]
	locs, err := c.List("/v1/"+k.versionType+"/"+newest.ID+"/localizations", nil)
	if err != nil {
		return nil, nil, err
	}
	return newest, byLocale(locs), nil
}

// versionInReview reports whether a version is with App Review or waiting to go there, when
// its text can't change and a new draft can't start.
func versionInReview(v *Resource) bool {
	switch v.Str("state") {
	case "READY_FOR_REVIEW", "WAITING_FOR_REVIEW", "IN_REVIEW":
		return true
	}
	return false
}

// metaDraft is the version a push writes a product's text to: the newest version when it's
// still a draft, or a new one that the first write creates.
type metaDraft struct {
	kind     metaKind
	parentID string
	id       string               // empty until the draft exists
	locs     map[string]*Resource // the draft's localizations by locale
}

func newMetaDraft(k metaKind, parentID string, newest *Resource, locs map[string]*Resource) *metaDraft {
	d := &metaDraft{kind: k, parentID: parentID}
	if newest != nil && newest.Str("state") == "PREPARE_FOR_SUBMISSION" {
		d.id, d.locs = newest.ID, locs
	}
	return d
}

// isNew reports whether a push has to start a new draft version first.
func (d *metaDraft) isNew() bool { return d.id == "" }

func (d *metaDraft) ensure(c *Client) error {
	if d.id != "" {
		return nil
	}
	v, err := c.CreateAt("/v1/"+d.kind.versionType, d.kind.versionType, nil,
		map[string]any{d.kind.versionRel: rel(d.kind.parentType, d.parentID)})
	if err != nil {
		return err
	}
	// A new version starts as a copy of the product's current text.
	locs, err := c.List("/v1/"+d.kind.versionType+"/"+v.ID+"/localizations", nil)
	if err != nil {
		return err
	}
	d.id, d.locs = v.ID, byLocale(locs)
	return nil
}

// write sets one locale's text on the draft. changed holds the fields that differ; full holds
// every field the repo sets, used when the locale doesn't exist in the draft yet.
func (d *metaDraft) write(c *Client, locale string, changed, full map[string]any) error {
	if err := d.ensure(c); err != nil {
		return err
	}
	if existing := d.locs[locale]; existing != nil {
		return c.PatchAt("/v2/"+d.kind.locType+"/"+existing.ID, d.kind.locType, existing.ID, changed, nil)
	}
	res, err := c.CreateAt("/v2/"+d.kind.locType, d.kind.locType, createAttrs(locale, full),
		map[string]any{"version": rel(d.kind.versionType, d.id)})
	if err != nil {
		return err
	}
	d.locs[locale] = res
	return nil
}
