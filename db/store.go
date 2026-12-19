package db

import (
	"context"
	"time"
)

// Store is the application's complete data-access interface. All SQL lives in
// this package; no handler or service writes its own queries (§10, §12).
//
// Phase 0: Ping, Migrate, Close.
// Phase 1: User, Session, Household, AppEvent methods.
// Later phases add Plan, Meal, Pricing, etc.
type Store interface {
	// ── Lifecycle ──────────────────────────────────────────────────────────

	Ping(ctx context.Context) error
	Migrate() error
	Close() error

	// ── Users (§9.1, §10.1) ───────────────────────────────────────────────

	CreateUser(ctx context.Context, username, passwordHash, role string) (*User, error)
	GetUserByUsername(ctx context.Context, username string) (*User, error)
	GetUserByID(ctx context.Context, id int64) (*User, error)
	UpdateUserPassword(ctx context.Context, userID int64, passwordHash string) error
	CountUsers(ctx context.Context) (int, error)
	ListUsers(ctx context.Context) ([]*User, error)
	SetUserRole(ctx context.Context, userID int64, role string) error
	DeleteUser(ctx context.Context, userID int64) error

	// ── Sessions (§9.3, §10.1) ────────────────────────────────────────────

	CreateSession(ctx context.Context, userID int64, tokenHash, ipAddr, userAgent string, expiresAt time.Time) (*Session, error)
	GetSessionByTokenHash(ctx context.Context, hash string) (*Session, error)
	DeleteSession(ctx context.Context, id int64) error
	DeleteUserSessions(ctx context.Context, userID int64) error
	SetSessionHousehold(ctx context.Context, sessionID, householdID int64) error
	TouchSession(ctx context.Context, id int64, at time.Time) error

	// ── Sign-in attempts / lockout (00034_login_attempts.sql) ─────────────

	RecordLoginAttempt(ctx context.Context, username, clientIP string, success bool, at time.Time) error
	FailedLoginTimes(ctx context.Context, username, clientIP string, since time.Time) ([]time.Time, error)
	ClearLoginFailures(ctx context.Context, username, clientIP string) error

	// ── Household (§10.1) ─────────────────────────────────────────────────

	CreateHousehold(ctx context.Context, p CreateHouseholdParams) (*Household, error)

	// GetHousehold returns nil, nil when there is no household with that id.
	GetHousehold(ctx context.Context, id int64) (*Household, error)
	ListHouseholds(ctx context.Context) ([]*Household, error)
	RenameHousehold(ctx context.Context, id int64, name string) error
	DeleteHousehold(ctx context.Context, id int64) error

	// ── Memberships + tenancy boundary (00032_multi_tenant.sql) ───────────

	UpsertMembership(ctx context.Context, householdID, userID int64, role string) error
	SetMembershipRole(ctx context.Context, householdID, userID int64, role string) error
	DeleteMembership(ctx context.Context, householdID, userID int64) error
	GetMembership(ctx context.Context, householdID, userID int64) (*HouseholdMembership, error)
	ListMembershipsForUser(ctx context.Context, userID int64) ([]*HouseholdMembership, error)
	ListMembershipsForHousehold(ctx context.Context, householdID int64) ([]*HouseholdMembership, error)
	ListAllMemberships(ctx context.Context) ([]*HouseholdMembership, error)

	// HouseholdOwns is the tenancy check for any id taken from a request.
	HouseholdOwns(ctx context.Context, householdID int64, kind ResourceKind, id int64) (bool, error)
	HouseholdUsesImage(ctx context.Context, householdID int64, kind ImageKind, name string) (bool, error)

	// ── Audit log (§9.3) ──────────────────────────────────────────────────

	LogEvent(ctx context.Context, e AppEvent) error

	// ── Stores (§10.1) ────────────────────────────────────────────────────

	CreateStore(ctx context.Context, p UpsertStoreParams) (*GroceryStore, error)
	ListStores(ctx context.Context, householdID int64) ([]*GroceryStore, error)
	DeleteStore(ctx context.Context, id int64) error
	// SetStoreShares sets every store's share_pct for the household at once;
	// stores left out of shares go to 0.
	SetStoreShares(ctx context.Context, householdID int64, shares map[int64]int) error

	// ── Preferences (§4.2, §4.3, §10.1) ──────────────────────────────────

	// UpsertPreferences replaces the household's preferences row (insert or replace).
	UpsertPreferences(ctx context.Context, p UpsertPreferencesParams) error
	SetStandingAsks(ctx context.Context, householdID int64, asks []MealAsk) error

	// GetPreferences returns the household's preferences, or a zero-value struct
	// with defaults when no row exists yet.
	GetPreferences(ctx context.Context, householdID int64) (*Preferences, error)

	// ── Allergies (§4.2, §10.1) ───────────────────────────────────────────

	// SetAllergies replaces all allergy rows for the household atomically.
	SetAllergies(ctx context.Context, householdID int64, terms []string) error

	// ListAllergies returns all allergy terms for the household.
	ListAllergies(ctx context.Context, householdID int64) ([]string, error)

	// ── Meal slot hints (§4.1, §10.1) ────────────────────────────────────

	// UpsertMealSlotHint inserts or replaces the hint for one slot.
	UpsertMealSlotHint(ctx context.Context, p UpsertMealSlotHintParams) error

	// GetMealSlotHints returns a row per slot (MealSlots), creating empty ones when absent.
	GetMealSlotHints(ctx context.Context, householdID int64) ([]*MealSlotHint, error)

	// ── Meal feedback (§4.4, §10.1) ───────────────────────────────────────

	CreateFeedback(ctx context.Context, p CreateFeedbackParams) (*MealFeedback, error)

	// ListFeedbackDigest returns up to limit most-recent feedback rows for prompt building.
	ListFeedbackDigest(ctx context.Context, householdID int64, limit int) ([]*MealFeedback, error)

	// ── AI runs (§7.7, §10.1) ─────────────────────────────────────────────

	CreateAIRun(ctx context.Context, p CreateAIRunParams) (*AIRun, error)
	GetAIRunTotals(ctx context.Context, householdID int64, from, to string) (*AIRunTotals, error)
	ListAIRunsByPurpose(ctx context.Context, householdID int64, from, to string) ([]*AIRunByPurpose, error)
	ListAIRunsByModel(ctx context.Context, householdID int64, from, to string) ([]*AIRunByModel, error)
	ListAIRunsDaily(ctx context.Context, householdID int64, from, to string) ([]*AIRunDaily, error)
	ListAIRuns(ctx context.Context, householdID int64, limit int) ([]*AIRun, error)

	// ── Pricing references (§7.7, 00029) ────────────────────────────────────

	ListPricingReferences(ctx context.Context) ([]*PricingReference, error)
	UpsertPricingReference(ctx context.Context, p UpsertPricingReferenceParams) (*PricingReference, error)
	GetPricingReference(ctx context.Context, id int64) (*PricingReference, error)
	DeletePricingReference(ctx context.Context, id int64) error
	ListModelCostMappings(ctx context.Context) ([]*ModelCostMapping, error)
	SetModelCostMapping(ctx context.Context, localModel string, referenceID int64) error
	DeleteModelCostMapping(ctx context.Context, localModel string) error
	PricingForModels(ctx context.Context, models []string) (map[string]*PricingReference, error)

	// ── Price tracking (finance dashboard) ──────────────────────────────────

	ListPriceTracking(ctx context.Context, householdID int64) ([]*PriceTrackingRow, error)
	GetWeeklySpend(ctx context.Context, householdID int64, from, to string) ([]*FinanceWeek, error)
	GetTopSpentItems(ctx context.Context, householdID int64, from, to string, limit int) ([]*FinanceTopItem, error)
	GetStoreSpend(ctx context.Context, householdID int64, from, to string) ([]*FinanceStoreSpend, error)
	GetFinanceTotals(ctx context.Context, householdID int64, from, to string) (actual, estimate, budget int64, err error)

	// ── Plans (§5, §7.3, §10.1) ──────────────────────────────────────────────

	CreatePlan(ctx context.Context, p CreatePlanParams) (*Plan, error)
	UpdatePlanStatus(ctx context.Context, planID int64, status string) error
	DeletePlan(ctx context.Context, householdID, planID int64) error
	DeleteAllPlansForHousehold(ctx context.Context, householdID int64) error
	CancelOtherPlansForWeek(ctx context.Context, householdID int64, weekStart string, keepPlanID int64) error
	GetLatestPlan(ctx context.Context, householdID int64) (*Plan, error)
	GetPlanByID(ctx context.Context, planID int64) (*Plan, error)
	ListPlans(ctx context.Context, householdID int64) ([]*Plan, error)
	ListPlansInRange(ctx context.Context, householdID int64, from, to string) ([]*Plan, error)
	GetPlanByWeekStart(ctx context.Context, householdID int64, weekStart string) (*Plan, error)

	// ── Meals (§5.2, §5.3, §10.1) ────────────────────────────────────────────

	CreateMeal(ctx context.Context, p CreateMealParams) (*Meal, error)
	ListMealsByPlan(ctx context.Context, planID int64) ([]*Meal, error)
	ListMealsByHouseholdRange(ctx context.Context, householdID int64, from, to string) ([]*Meal, error)
	UpdateMealLocked(ctx context.Context, mealID int64, locked bool) error

	// ── Meal recipes (§5.2, §10.1) ───────────────────────────────────────────

	CreateMealRecipe(ctx context.Context, p CreateMealRecipeParams) error
	GetMealRecipe(ctx context.Context, mealID int64) (*MealRecipe, error)
	SetMealSteps(ctx context.Context, mealID int64, stepsJSON string, servings int) error

	// ── Meal ingredients (§5.2, §6.3, §10.1) ────────────────────────────────

	CreateMealIngredient(ctx context.Context, p CreateMealIngredientParams) error
	SetMealIngredientItem(ctx context.Context, ingredientID int64, itemID *int64, normalizedTerm string) error
	ListIngredientsByMeal(ctx context.Context, mealID int64) ([]*MealIngredient, error)
	ListIngredientsByPlan(ctx context.Context, planID int64) ([]*MealIngredient, error)
	ListMealTitlesByIngredientID(ctx context.Context, planID int64) (map[int64]MealRef, error)

	// ── Price cache (§6.0, §6.5) ──────────────────────────────────────────────

	UpsertPriceCache(ctx context.Context, p UpsertPriceCacheParams) error
	GetPriceCache(ctx context.Context, storeID int64, normalizedTerm string) (*PriceCache, error)

	// ── Manual prices (§6.2 ManualProvider) ──────────────────────────────────

	UpsertManualPrice(ctx context.Context, p UpsertManualPriceParams) error
	GetManualPrice(ctx context.Context, storeID int64, region, normalizedTerm string) (*ManualPrice, error)
	ListManualPrices(ctx context.Context, storeID int64) ([]*ManualPrice, error)
	DeleteManualPrice(ctx context.Context, id int64) error

	// ── Item↔product map (§6.3) ───────────────────────────────────────────────

	UpsertItemProductMap(ctx context.Context, p UpsertItemProductMapParams) error
	GetItemProductMap(ctx context.Context, storeID int64, normalizedTerm string) (*ItemProductMap, error)

	// ── Scrape configs (§6.7) ─────────────────────────────────────────────────

	CreateScrapeConfig(ctx context.Context, p CreateScrapeConfigParams) (*ScrapeConfig, error)
	GetScrapeConfigByStore(ctx context.Context, storeID int64) (*ScrapeConfig, error)
	ListScrapeConfigs(ctx context.Context) ([]*ScrapeConfig, error)
	UpdateScrapeConfig(ctx context.Context, p UpdateScrapeConfigParams) error

	// MarkScrapeConfigBlocked records that storeID's scraper hit a bot wall a
	// human needs to clear; ClearScrapeConfigBlocked blanks that state once
	// solved (see ScrapeConfig.Blocked).
	MarkScrapeConfigBlocked(ctx context.Context, storeID int64, reason, blockedURL string) error
	ClearScrapeConfigBlocked(ctx context.Context, storeID int64) error

	// UpsertScrapeClearance saves the cookies an admin obtained for storeID
	// (live-solve or pasted manually), replacing any earlier clearance.
	// GetScrapeClearance returns nil, nil when none exists.
	UpsertScrapeClearance(ctx context.Context, p ScrapeClearance) error
	GetScrapeClearance(ctx context.Context, storeID int64) (*ScrapeClearance, error)
	DeleteScrapeClearance(ctx context.Context, storeID int64) error

	// ── Shopping list (§5.1, §6.4) ───────────────────────────────────────────

	CreateShoppingListItem(ctx context.Context, p CreateShoppingListItemParams) (*ShoppingListItem, error)
	ListShoppingListItems(ctx context.Context, planID int64) ([]*ShoppingListItem, error)
	ListShoppingList(ctx context.Context, householdID, planID int64, withOpen bool) ([]*ShoppingListItem, error)
	SettleAddedItem(ctx context.Context, id, planID int64) error
	DeleteAddedItem(ctx context.Context, id int64) error
	GetShoppingListItem(ctx context.Context, id int64) (*ShoppingListItem, error)
	UpdateShoppingListItemPrice(ctx context.Context, p UpdateShoppingListItemPriceParams) error
	UpdateShoppingListItemQuantity(ctx context.Context, id int64, needQuantity, buyQuantity, packSize float64, lineTotalCents int64, pantryQtyUsed float64, inPantry bool) error
	SetShoppingListItemNeed(ctx context.Context, id int64, needQuantity float64) error
	CheckShoppingListItem(ctx context.Context, id int64, checked bool) error
	DeleteShoppingListItem(ctx context.Context, id int64) error
	DeleteShoppingListItems(ctx context.Context, planID int64) error
	DeleteAllShoppingListItemsForHousehold(ctx context.Context, householdID int64) error
	GetShoppingListSpend(ctx context.Context, planID int64) (*ShoppingSpend, error)

	// ── Plan total (§6.4) ─────────────────────────────────────────────────────

	UpdatePlanTotal(ctx context.Context, planID int64, totalCents int64, confidenceSummary string) error

	// On-hand food named at generation time (00036_plan_on_hand.sql).
	SetPlanOnHand(ctx context.Context, planID int64, names []string) error
	GetPlanOnHand(ctx context.Context, planID int64) ([]string, error)

	// The generate dialog's submission, kept per plan (00041_plan_gen_request.sql).
	SetPlanRequest(ctx context.Context, planID int64, req PlanRequest) error
	GetPlanRequest(ctx context.Context, planID int64) (*PlanRequest, error)
	ListPlanRequests(ctx context.Context, householdID int64, limit int) ([]*StoredPlanRequest, error)

	// ── Spend stats (§5.5) ────────────────────────────────────────────────────

	GetSpendStats(ctx context.Context, householdID int64, from, to string) (*SpendStats, error)

	// ── Meals - additional (§5.2, §5.6, §7.6) ───────────────────────────────

	GetMealByID(ctx context.Context, mealID int64) (*Meal, error)
	DeleteMeal(ctx context.Context, mealID int64) error
	// Side dishes (00047_dessert_and_sides.sql) - see db/meal_sides.go.
	ListSidesByPlan(ctx context.Context, planID int64) ([]*Meal, error)
	ListSidesByMeal(ctx context.Context, mealID int64) ([]*Meal, error)
	ReplaceMeal(ctx context.Context, oldID int64, p CreateMealParams) (*Meal, error)
	SetMealBaseline(ctx context.Context, mealID int64) error
	ScaleMealFromBaseline(ctx context.Context, mealID int64, factor float64) error
	MoveMeal(ctx context.Context, mealID int64, day, slot string) (displaced string, err error)
	ExtendMealCooked(ctx context.Context, mealID int64, extra int) error
	SetMealCooked(ctx context.Context, mealID int64, cooked int) error
	UpdateMealLeftover(ctx context.Context, mealID int64, isLeftover bool, sourceMealID *int64) error
	UpdateMealTitle(ctx context.Context, mealID int64, title, effort string, servings, cookedPortions int) error
	DeleteMealIngredients(ctx context.Context, mealID int64) error
	SetMealStatus(ctx context.Context, mealID int64, status string) error

	// The saved recipe a meal is made from (00043_meal_catalog_recipe.sql).
	SetMealCatalogRecipe(ctx context.Context, mealID int64, recipeID *int64) error
	ListMealsByCatalogRecipe(ctx context.Context, recipeID int64, fromDate string) ([]*Meal, error)
	ListLeftoversSourcedFromMeal(ctx context.Context, mealID int64) ([]*Meal, error)

	// ── Plan days (§5.6) ──────────────────────────────────────────────────────

	ListPlanDays(ctx context.Context, planID int64) ([]*PlanDay, error)
	ListHouseholdMembers(ctx context.Context, householdID int64) ([]*HouseholdMember, error)
	GetHouseholdMember(ctx context.Context, householdID, id int64) (*HouseholdMember, error)
	CreateHouseholdMember(ctx context.Context, p CreateHouseholdMemberParams) (int64, error)
	UpdateHouseholdMember(ctx context.Context, p UpdateHouseholdMemberParams) error
	DeleteHouseholdMember(ctx context.Context, householdID, id int64) error
	SumPortionFactors(ctx context.Context, householdID int64, ids []int64) (float64, int, error)
	CountHouseholdMembers(ctx context.Context, householdID int64) (int, error)

	UpsertPlanDay(ctx context.Context, p UpsertPlanDayParams) error
	GetPlanDay(ctx context.Context, planID int64, date string) (*PlanDay, error)
	SetPlanDayStatus(ctx context.Context, planID int64, date, status string) error
	ListLeftoversSourcedFrom(ctx context.Context, planID int64, date string) ([]*Meal, error)
	ScaleMealsForDay(ctx context.Context, planID int64, date string, portions float64) (ScaleDayResult, error)
	ScaleMealsForDayBySlot(ctx context.Context, planID int64, date string, base float64, slotPortions map[string]float64) (ScaleDayResult, error)

	// ── Pantry items (§5.4) ───────────────────────────────────────────────────

	CreatePantryItem(ctx context.Context, p CreatePantryItemParams) (*PantryItem, error)
	ListPantryItems(ctx context.Context, householdID int64) ([]*PantryItem, error)
	UpdatePantryItem(ctx context.Context, p UpdatePantryItemParams) error
	GetPantryItemByTerm(ctx context.Context, householdID int64, term string) (*PantryItem, error)

	GetItemByAlias(ctx context.Context, householdID int64, alias string) (*Item, error)
	CreateItemAlias(ctx context.Context, householdID, itemID int64, alias, source string) error
	ListItemAliases(ctx context.Context, householdID, itemID int64) ([]*ItemAlias, error)
	DeleteItemAlias(ctx context.Context, householdID, id int64) error
	MergeItems(ctx context.Context, householdID, from, to int64) error
	RenameIngredientsForItem(ctx context.Context, itemID int64, name, normalizedTerm, fromDate string) error
	RenameCatalogRecipeIngredient(ctx context.Context, id int64, name string) error
	SetShoppingListItemItem(ctx context.Context, id int64, itemID *int64) error

	AppendChatMessage(ctx context.Context, householdID int64, role, content, auditJSON string) (int64, error)
	ListChatMessages(ctx context.Context, householdID int64, limit int) ([]*ChatMessage, error)
	ClearChatMessages(ctx context.Context, householdID int64) error
	DeletePantryItem(ctx context.Context, id int64) error
	DeleteAllPantryItemsForHousehold(ctx context.Context, householdID int64) error
	SetPantryItemItem(ctx context.Context, id int64, itemID *int64) error

	// ── Shopping list - pantry flag (§5.4) ───────────────────────────────────

	MarkShoppingListItemInPantry(ctx context.Context, id int64, inPantry bool) error

	// ── Recipe catalog (§5.7) ─────────────────────────────────────────────────

	CreateCatalogRecipe(ctx context.Context, p CreateCatalogRecipeParams) (*CatalogRecipe, error)
	GetCatalogRecipe(ctx context.Context, id int64) (*CatalogRecipe, error)
	GetCatalogRecipeByTitle(ctx context.Context, householdID int64, title string) (*CatalogRecipe, error)
	ListCatalogRecipes(ctx context.Context, householdID int64) ([]*CatalogRecipe, error)
	FilterCatalogRecipes(ctx context.Context, householdID int64, f CatalogRecipeFilter) ([]*CatalogRecipe, error)
	DeleteCatalogRecipe(ctx context.Context, id int64) error
	DeleteAllCatalogRecipesForHousehold(ctx context.Context, householdID int64) error
	UpdateCatalogRecipe(ctx context.Context, p UpdateCatalogRecipeParams) error
	ClearCatalogRecipeImage(ctx context.Context, id int64) error
	DeleteCatalogRecipeIngredients(ctx context.Context, catalogRecipeID int64) error
	DeleteCatalogRecipeSteps(ctx context.Context, catalogRecipeID int64) error
	AddCatalogRecipeIngredient(ctx context.Context, catalogRecipeID int64, name, quantity, unit string, position int) error
	ListCatalogRecipeIngredients(ctx context.Context, catalogRecipeID int64) ([]*CatalogRecipeIngredient, error)
	AddCatalogRecipeStep(ctx context.Context, catalogRecipeID int64, position int, text string) error
	ListCatalogRecipeSteps(ctx context.Context, catalogRecipeID int64) ([]*CatalogRecipeStep, error)

	// ── Items catalog + quantity conversions (00010_items.sql) ───────────────

	CreateItem(ctx context.Context, p CreateItemParams) (*Item, error)
	GetItem(ctx context.Context, id int64) (*Item, error)
	GetItemByTerm(ctx context.Context, householdID int64, term string) (*Item, error)
	ListItems(ctx context.Context, householdID int64) ([]*Item, error)
	FilterItems(ctx context.Context, householdID int64, f ItemFilter) ([]*Item, error)
	UpdateItem(ctx context.Context, p UpdateItemParams) error
	DeleteItem(ctx context.Context, id int64) error
	SetItemImage(ctx context.Context, id int64, imagePath, attribution string) error
	ClearItemImage(ctx context.Context, id int64) error
	SetItemImageSource(ctx context.Context, id int64, sourceURL, attribution string) error

	UpsertUnitConversion(ctx context.Context, p UpsertUnitConversionParams) error
	ListGlobalConversions(ctx context.Context) ([]*UnitConversion, error)
	ListConversionsForItem(ctx context.Context, itemID int64) ([]*UnitConversion, error)
	DeleteUnitConversion(ctx context.Context, itemID, id int64) error
	ReplaceDerivedItemConversions(ctx context.Context, itemID int64, edges []UpsertUnitConversionParams) error

	UpsertItemStorePackage(ctx context.Context, p UpsertItemStorePackageParams) error
	ListPackagesForItem(ctx context.Context, itemID int64) ([]*ItemStorePackage, error)
	ListPackagesForStore(ctx context.Context, storeID int64) ([]*ItemStorePackage, error)
	GetItemStorePackage(ctx context.Context, itemID, storeID int64) (*ItemStorePackage, error)
	DeleteItemStorePackage(ctx context.Context, itemID, id int64) error
	SetItemStorePreferred(ctx context.Context, itemID, storeID int64, preferred bool) error
	// SetStoreItems makes itemIDs exactly the items bought only at storeID.
	SetStoreItems(ctx context.Context, householdID, storeID int64, itemIDs []int64) error
	ListPriceHistory(ctx context.Context, itemID, storeID int64) ([]*PriceHistoryEntry, error)
	ListPriceHistoryForItem(ctx context.Context, itemID int64) ([]*PriceHistoryEntry, error)

	// ── Search (§8.4c) ────────────────────────────────────────────────────────

	SearchCatalogRecipes(ctx context.Context, householdID int64, q string) ([]*CatalogRecipe, error)
	SearchPantryItems(ctx context.Context, householdID int64, q string) ([]*PantryItem, error)
	SearchMealTitles(ctx context.Context, householdID int64, q string) ([]*Meal, error)

	// ── Pantry - barcode & filter (§5.8) ──────────────────────────────────────

	FilterPantryItems(ctx context.Context, householdID int64, q string) ([]*PantryItem, error)
	GetPantryItemByBarcode(ctx context.Context, householdID int64, code string) (*PantryItem, error)
	IncrementPantryItem(ctx context.Context, id int64, delta float64) error

	// ── Item product map - barcode (§8.4d) ────────────────────────────────────

	GetItemProductMapByBarcode(ctx context.Context, householdID int64, code string) (*ItemProductMap, error)

	// ── Settings (see package settings) ───────────────────────────────────────

	SeedSetting(ctx context.Context, key, value string) error
	SetSetting(ctx context.Context, key, value string) error
	ListSettings(ctx context.Context) ([]*Setting, error)
	GetSetting(ctx context.Context, key string) (*Setting, error)

	// ── Encrypted secrets (see package cryptbox) ─────────────────────────────

	SetSecret(ctx context.Context, key, ciphertext string) error
	GetSecret(ctx context.Context, key string) (string, bool, error)

	// ── Home Assistant sync map (00012_ha_sync.sql) ─────────────────────────

	UpsertHASyncRow(ctx context.Context, p UpsertHASyncRowParams) (*HASyncRow, error)
	ListHASyncRows(ctx context.Context, householdID int64) ([]*HASyncRow, error)
	GetHASyncByTerm(ctx context.Context, householdID int64, term string) (*HASyncRow, error)
	SetHASyncPushed(ctx context.Context, id int64, haUID, haStatus, summary string, localChecked bool) error
	SetHASyncPulled(ctx context.Context, id int64, haStatus string, localChecked bool) error
	DeleteHASyncRow(ctx context.Context, id int64) error

	// ── Audit log reader (app_events, written by LogEvent above) ───────────

	ListEvents(ctx context.Context, limit int) ([]*AppEventRow, error)

	// ── LLM call log (00039_llm_calls.sql, the Audit Log's LLM rows) ───────

	InsertLLMCall(ctx context.Context, c LLMCall) error
	ListLLMCalls(ctx context.Context, limit int) ([]*LLMCall, error)
	ListLLMCallsForPlan(ctx context.Context, householdID, planID int64) ([]*LLMCall, error)
}
