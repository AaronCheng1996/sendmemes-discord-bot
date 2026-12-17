package discord

import (
	"errors"
	"strings"
	"testing"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/bwmarrin/discordgo"
	"github.com/stretchr/testify/require"
)

func TestIsForumType(t *testing.T) {
	t.Parallel()

	require.True(t, isForumType(discordgo.ChannelTypeGuildForum))
	require.True(t, isForumType(discordgo.ChannelTypeGuildMedia))
	require.False(t, isForumType(discordgo.ChannelTypeGuildText))
	require.False(t, isForumType(discordgo.ChannelTypeGuildPublicThread))
}

func TestAlbumFolders(t *testing.T) {
	t.Parallel()

	require.Equal(t, []string{"梗圖", "動物", "貓"}, albumFolders(&entity.Album{Name: "貓", SourcePath: "/梗圖/ 動物 //貓/"}))
	require.Equal(t, []string{"Cats"}, albumFolders(&entity.Album{Name: "Cats"}), "an unsynced album has only its name")
}

func TestForumPostName(t *testing.T) {
	t.Parallel()

	require.Equal(t, "Cats", forumPostName(&entity.Album{ID: 3, Name: "  Cats "}))
	require.Equal(t, "Album #3", forumPostName(&entity.Album{ID: 3}))

	long := forumPostName(&entity.Album{Name: strings.Repeat("貓", 150)})
	require.Len(t, []rune(long), forumPostNameMax)
	require.True(t, strings.HasSuffix(long, "…"))
}

func TestForumTagsFor(t *testing.T) {
	t.Parallel()

	tags := []discordgo.ForumTag{
		{ID: "t-cats", Name: "cats"},
		{ID: "t-memes", Name: " Memes "},
		{ID: "t-mod", Name: "Animals", Moderated: true},
		{ID: "t-other", Name: "Other"},
	}
	folders := []string{"Memes", "Animals", "Cats"}

	require.Equal(t, []string{"t-memes", "t-cats"}, forumTagsFor(tags, folders, false),
		"root first, any case; a moderated tag needs Manage Threads")
	require.Equal(t, []string{"t-memes", "t-mod", "t-cats"}, forumTagsFor(tags, folders, true))
	require.Empty(t, forumTagsFor(tags, []string{"Games"}, true))
	require.Empty(t, forumTagsFor(nil, folders, true))

	// One tag per folder name, and never more than Discord allows.
	many := make([]discordgo.ForumTag, 0, 8)
	names := make([]string, 0, 8)

	for _, n := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
		many = append(many, discordgo.ForumTag{ID: "t-" + n, Name: n})
		names = append(names, n)
	}

	names = append(names, "a")
	require.Equal(t, []string{"t-a", "t-b", "t-c", "t-d", "t-e"}, forumTagsFor(many, names, false))
}

func TestPostTagsRequiredTag(t *testing.T) {
	t.Parallel()

	b := &Bot{}
	album := &entity.Album{Name: "Cats", SourcePath: "Memes/Cats"}
	forum := &discordgo.Channel{ID: "f", AvailableTags: []discordgo.ForumTag{{ID: "t-games", Name: "Games"}}}

	tags, err := b.postTags(forum, album)
	require.NoError(t, err, "a forum that requires no tag takes a post without one")
	require.Empty(t, tags)

	forum.Flags = discordgo.ChannelFlagRequireTag
	_, err = b.postTags(forum, album)
	require.True(t, errors.Is(err, errForumNeedsTag))
	require.ErrorContains(t, err, "Memes/Cats")

	forum.AvailableTags = append(forum.AvailableTags, discordgo.ForumTag{ID: "t-memes", Name: "memes"})
	tags, err = b.postTags(forum, album)
	require.NoError(t, err)
	require.Equal(t, []string{"t-memes"}, tags)
}

func TestCatalogTally(t *testing.T) {
	t.Parallel()

	var tally catalogTally
	require.False(t, tally.any())

	for range catalogFailuresListed + 5 {
		tally.fail("A", errNothingPosted)
	}

	require.True(t, tally.any())
	require.Equal(t, catalogFailuresListed+5, tally.failed)
	require.Len(t, tally.failures, catalogFailuresListed, "the names are capped, the count is not")
}
