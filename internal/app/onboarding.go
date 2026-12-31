package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/syudead/vv/internal/domain"
)

type OnboardingStore interface {
	OnboardingStep(ctx context.Context) (domain.OnboardingStep, error)

	SaveOnboardingStep(ctx context.Context, step domain.OnboardingStep) error

	Interests(ctx context.Context) ([]domain.InterestStatus, error)

	PickInterests(ctx context.Context, interests []domain.Interest) ([]domain.SmartFolder, error)
}

type Onboarding struct {
	store OnboardingStore
}

func NewOnboarding(store OnboardingStore) *Onboarding {
	return &Onboarding{store: store}
}

func (o *Onboarding) Step(ctx context.Context) (domain.OnboardingStep, error) {
	return o.store.OnboardingStep(ctx)
}

var ErrInvalidOnboardingStep = errors.New("invalid onboarding step")

func (o *Onboarding) SetStep(ctx context.Context, step domain.OnboardingStep) (domain.OnboardingStep, error) {
	if !step.Valid() {
		return "", fmt.Errorf("%w: %q", ErrInvalidOnboardingStep, step)
	}
	if err := o.store.SaveOnboardingStep(ctx, step); err != nil {
		return "", err
	}
	return step, nil
}

func (o *Onboarding) Interests(ctx context.Context) ([]domain.InterestStatus, error) {
	return o.store.Interests(ctx)
}

func (o *Onboarding) PickInterests(ctx context.Context, ids []string) (domain.InterestPickResult, error) {
	interests, err := domain.PickInterests(ids)
	if err != nil {
		return domain.InterestPickResult{}, err
	}
	folders, err := o.store.PickInterests(ctx, interests)
	if err != nil {
		return domain.InterestPickResult{}, err
	}
	return domain.InterestPickResult{Folders: folders}, nil
}
