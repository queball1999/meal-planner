package db

// SlotDessert is the one optional slot: never planned unless asked for, and a
// day without one is not missing a meal.
const SlotDessert = "dessert"

// RegularSlots are the meals every day is expected to have, in day order.
var RegularSlots = []string{"breakfast", "lunch", "dinner"}

// MealSlots is every slot a meal can sit in, in day order: RegularSlots plus
// dessert (00047_dessert_and_sides.sql).
var MealSlots = []string{"breakfast", "lunch", "dinner", SlotDessert}

// ValidSlot reports whether s is one of MealSlots.
func ValidSlot(s string) bool {
	for _, v := range MealSlots {
		if v == s {
			return true
		}
	}
	return false
}
