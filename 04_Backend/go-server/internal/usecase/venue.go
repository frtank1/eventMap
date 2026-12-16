package usecase

import (
	"context"
	"errors"

	"github.com/frtank1/eventmap/backend/internal/entity"
)

// ErrCatalogUnavailable: the building catalog (a separate map-data service) did not answer.
var ErrCatalogUnavailable = errors.New("venue catalog unavailable")

// ValidateVenue: "" when the reference is acceptable, otherwise the message for the client.
func ValidateVenue(ctx context.Context, c VenueCatalog, v *entity.EventVenue) (string, error) {
	if v == nil {
		return "", nil
	}
	if !v.StructureValid() {
		return "Некорректная привязка здания, этажа или помещения", nil
	}
	b, err := c.Building(ctx, v.BuildingID)
	if errors.Is(err, ErrCatalogUnavailable) {
		// A clear "try later" instead of a wrong "building not found".
		return "Каталог зданий временно недоступен. Попробуйте позже", nil
	}
	if err != nil {
		return "", err
	}
	if b == nil {
		return "Здание не найдено в каталоге", nil
	}
	if !b.Accepts(v) {
		return "Этаж или помещение изменились. Обновите план и выберите место заново", nil
	}
	return "", nil
}
