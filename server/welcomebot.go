package main

import (
	"bytes"
	"fmt"
	"html/template"
	"strings"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/pkg/errors"
)

const (
	defaultPerPage = 100
	defaultPage    = 0
)

func (p *Plugin) constructMessageTemplate(userID, teamID string) *MessageTemplate {
	data := &MessageTemplate{}
	var err *model.AppError

	if len(userID) > 0 {
		if data.User, err = p.API.GetUser(userID); err != nil {
			p.API.LogError("failed to query user", "user_id", userID)
			return nil
		}
	}

	if len(teamID) > 0 {
		if data.Team, err = p.API.GetTeam(teamID); err != nil {
			p.API.LogError("failed to query team", "team_id", teamID)
			return nil
		}
	}

	if data.Townsquare, err = p.API.GetChannelByName(teamID, "town-square", false); err != nil {
		p.API.LogError("failed to query town-square", "team_id", teamID)
		return nil
	}

	if data.User != nil {
		if data.DirectMessage, err = p.API.GetDirectChannel(userID, p.botUserID); err != nil {
			p.API.LogError("failed to query direct message channel", "user_id", userID)
			return nil
		}
	}

	data.UserDisplayName = data.User.GetDisplayName(model.ShowNicknameFullName)
	data.SiteURL = p.getSiteURL()

	return data
}

func (p *Plugin) newGlobalMessageTemplate(user *model.User) (*MessageTemplate, error) {
	directMessage, appErr := p.API.GetDirectChannel(user.Id, p.botUserID)
	if appErr != nil {
		return nil, errors.Wrap(appErr, "failed to query direct message channel")
	}

	return &MessageTemplate{
		User:            user,
		DirectMessage:   directMessage,
		UserDisplayName: user.GetDisplayName(model.ShowNicknameFullName),
		SiteURL:         p.getSiteURL(),
	}, nil
}

func (p *Plugin) getSiteURL() string {
	siteURL := "http://localhost:8065"

	config := p.API.GetConfig()

	if config == nil || config.ServiceSettings.SiteURL == nil || len(*config.ServiceSettings.SiteURL) == 0 {
		return siteURL
	}

	return *config.ServiceSettings.SiteURL
}

func (p *Plugin) newSampleMessageTemplate(teamName string, userID string) (*MessageTemplate, error) {
	data := &MessageTemplate{}
	var err *model.AppError

	if data.User, err = p.API.GetUser(userID); err != nil {
		p.API.LogError("failed to query user", "user_id", userID, "err", err)
		return nil, fmt.Errorf("failed to query user %s: %w", userID, err)
	}

	if data.Team, err = p.API.GetTeamByName(strings.ToLower(teamName)); err != nil {
		p.API.LogError("failed to query team", "team_name", teamName, "err", err)
		return nil, fmt.Errorf("failed to query team %s: %w", teamName, err)
	}

	if data.Townsquare, err = p.API.GetChannelByName(data.Team.Id, "town-square", false); err != nil {
		p.API.LogError("failed to query town-square", "team_name", data.Team.Name)
		return nil, fmt.Errorf("failed to query town-square %s: %w", data.Team.Name, err)
	}

	if data.DirectMessage, err = p.API.GetDirectChannel(data.User.Id, p.botUserID); err != nil {
		p.API.LogError("failed to query direct message channel", "user_name", data.User.Username)
		return nil, fmt.Errorf("failed to query direct message channel %s: %w", data.User.Id, err)
	}

	data.UserDisplayName = data.User.GetDisplayName(model.ShowNicknameFullName)
	data.SiteURL = p.getSiteURL()

	return data, nil
}

func (p *Plugin) previewWelcomeMessage(teamName string, args *model.CommandArgs, configMessage ConfigMessage) error {
	messageTemplate, err := p.newSampleMessageTemplate(teamName, args.UserId)
	if err != nil {
		return err
	}

	post, err := p.renderWelcomeMessage(*messageTemplate, configMessage)
	if err != nil {
		return err
	}
	post.ChannelId = args.ChannelId
	_ = p.API.SendEphemeralPost(args.UserId, post)

	return nil
}

func renderTemplate(name string, lines []string, data any) (string, error) {
	tmpl, err := template.New(name).Parse(strings.Join(lines, "\n"))
	if err != nil {
		return "", fmt.Errorf("failed to parse %s template: %w", name, err)
	}

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return "", fmt.Errorf("failed to execute %s template: %w", name, err)
	}

	return buf.String(), nil
}

func (p *Plugin) renderWelcomeMessage(messageTemplate MessageTemplate, configMessage ConfigMessage) (*model.Post, error) {
	message, err := renderTemplate(templateNameResponse, configMessage.Message, messageTemplate)
	if err != nil {
		return nil, err
	}

	attachMessage, err := renderTemplate("AttachmentResponse", configMessage.AttachmentMessage, messageTemplate)
	if err != nil {
		return nil, err
	}

	actionButtons := make([]*model.PostAction, 0)

	for _, configAction := range configMessage.Actions {
		if configAction.ActionType == actionTypeButton {
			actionButton := &model.PostAction{
				Name: configAction.ActionDisplayName,
				Integration: &model.PostActionIntegration{
					Context: map[string]interface{}{
						"action":  configAction.ActionName,
						"team_id": messageTemplate.Team.Id,
						"user_id": messageTemplate.User.Id,
					},
					URL: fmt.Sprintf("%v/plugins/%v/addchannels", p.getSiteURL(), manifest.Id),
				},
			}

			actionButtons = append(actionButtons, actionButton)
		}
	}

	post := &model.Post{
		Message: message,
		UserId:  p.botUserID,
	}

	if len(configMessage.AttachmentMessage) > 0 || len(actionButtons) > 0 {
		sa1 := &model.SlackAttachment{
			Text: attachMessage,
		}

		if len(actionButtons) > 0 {
			sa1.Actions = actionButtons
		}

		attachments := make([]*model.SlackAttachment, 0)
		attachments = append(attachments, sa1)
		post.Props = map[string]interface{}{
			"attachments": attachments,
		}
	}

	return post, nil
}

func (p *Plugin) processWelcomeMessage(messageTemplate MessageTemplate, configMessage ConfigMessage) {
	time.Sleep(time.Second * time.Duration(configMessage.DelayInSeconds))

	siteURL := p.getSiteURL()
	if strings.Contains(siteURL, "localhost") || strings.Contains(siteURL, "127.0.0.1") {
		p.API.LogWarn(`Site url is set to localhost or 127.0.0.1.  For this to work properly you must also set "AllowedUntrustedInternalConnections": "127.0.0.1" in config.json`)
	}

	p.runAutomaticActions(messageTemplate, configMessage)

	post, err := p.renderWelcomeMessage(messageTemplate, configMessage)
	if err != nil {
		p.API.LogError(
			"Failed to render welcome message",
			"user_id", messageTemplate.User.Id,
			"team_id", messageTemplate.Team.Id,
			"err", err.Error(),
		)
		return
	}
	post.ChannelId = messageTemplate.DirectMessage.Id

	if _, err := p.API.CreatePost(post); err != nil {
		p.API.LogError(
			"We could not create the response post",
			"user_id", post.UserId,
			"err", err.Error(),
		)
	}
}

func (p *Plugin) runAutomaticActions(messageTemplate MessageTemplate, configMessage ConfigMessage) {
	for _, configAction := range configMessage.Actions {
		if configAction.ActionType != actionTypeAutomatic {
			continue
		}

		action := &Action{}
		action.UserID = messageTemplate.User.Id
		action.Context = &ActionContext{}
		action.Context.TeamID = messageTemplate.Team.Id
		action.Context.UserID = messageTemplate.User.Id
		action.Context.Action = "automatic"

		for _, channelName := range configAction.ChannelsAddedTo {
			p.joinChannel(action, channelName)
		}
	}
}

func (p *Plugin) renderGlobalWelcomeMessage(messageTemplate MessageTemplate, configMessage ConfigMessage) (*model.Post, error) {
	message, err := renderTemplate(templateNameResponse, configMessage.GlobalWelcomeMessage, messageTemplate)
	if err != nil {
		return nil, err
	}

	return &model.Post{
		Message: message,
		UserId:  p.botUserID,
	}, nil
}

func (p *Plugin) previewGlobalWelcomeMessage(args *model.CommandArgs, configMessage ConfigMessage) error {
	user, appErr := p.API.GetUser(args.UserId)
	if appErr != nil {
		return errors.Wrap(appErr, "failed to query user")
	}

	messageTemplate, err := p.newGlobalMessageTemplate(user)
	if err != nil {
		return err
	}

	post, err := p.renderGlobalWelcomeMessage(*messageTemplate, configMessage)
	if err != nil {
		return err
	}
	post.ChannelId = args.ChannelId
	_ = p.API.SendEphemeralPost(args.UserId, post)

	return nil
}

func (p *Plugin) processGlobalWelcomeMessage(messageTemplate MessageTemplate, configMessage ConfigMessage) {
	post, err := p.renderGlobalWelcomeMessage(messageTemplate, configMessage)
	if err != nil {
		p.API.LogError("Failed to render global welcome message", "user_id", messageTemplate.User.Id, "err", err.Error())
		return
	}

	time.Sleep(time.Second * time.Duration(configMessage.DelayInSeconds))

	post.ChannelId = messageTemplate.DirectMessage.Id

	if _, appErr := p.API.CreatePost(post); appErr != nil {
		p.API.LogError("We could not create the global welcome post", "user_id", messageTemplate.User.Id, "err", appErr.Error())
	}
}

func (p *Plugin) processActionMessage(messageTemplate MessageTemplate, action *Action, configMessageAction ConfigMessageAction) {
	for _, channelName := range configMessageAction.ChannelsAddedTo {
		p.joinChannel(action, channelName)
	}

	tmpMsg, _ := template.New(templateNameResponse).Parse(strings.Join(configMessageAction.ActionSuccessfulMessage, "\n"))
	var message bytes.Buffer
	err := tmpMsg.Execute(&message, messageTemplate)
	if err != nil {
		p.API.LogError(
			"Failed to execute message template",
			"err", err.Error(),
		)
	}

	post := &model.Post{
		Message:   message.String(),
		ChannelId: messageTemplate.DirectMessage.Id,
		UserId:    p.botUserID,
	}

	if _, err := p.API.CreatePost(post); err != nil {
		p.API.LogError(
			"We could not create the response post",
			"user_id", post.UserId,
			"err", err.Error(),
		)
	}
}

func (p *Plugin) joinChannel(action *Action, channelName string) {
	if channelName == "*" {
		p.joinAllPublicChannels(action)
		return
	}

	channel, err := p.API.GetChannelByName(action.Context.TeamID, channelName, false)
	if err != nil {
		p.API.LogError("failed to get channel, continuing to the next channel", "channel_name", channelName, "user_id", action.Context.UserID, "error", err.Error())
		return
	}

	p.addUserToChannel(action, channel)
}

func (p *Plugin) joinAllPublicChannels(action *Action) {
	user, appErr := p.API.GetUser(action.Context.UserID)
	if appErr != nil {
		p.API.LogError("Failed to get user", "user_id", action.Context.UserID, "error", appErr.Error())
		return
	}

	if user.IsGuest() {
		p.API.LogInfo("Not adding guest user to all public channels", "user_id", user.Id, "team_id", action.Context.TeamID)
		return
	}

	for page := defaultPage; ; page++ {
		channels, appErr := p.API.GetPublicChannelsForTeam(action.Context.TeamID, page, defaultPerPage)
		if appErr != nil {
			p.API.LogError("Failed to get all the public channels for the team", "team_id", action.Context.TeamID, "error", appErr.Error())
			return
		}

		for _, channel := range channels {
			p.addUserToChannel(action, channel)
		}

		if len(channels) < defaultPerPage {
			return
		}
	}
}

func (p *Plugin) addUserToChannel(action *Action, channel *model.Channel) {
	// Channel welcomes are only supported for open channels — skip the add
	// entirely so auto-join config cannot accidentally welcome users into
	// private, direct, or group channels regardless of KV store contents.
	if channel.Type != model.ChannelTypeOpen {
		return
	}

	if _, appErr := p.API.GetChannelMember(channel.Id, action.Context.UserID); appErr == nil {
		return
	}

	if _, err := p.API.AddChannelMember(channel.Id, action.Context.UserID); err != nil {
		p.API.LogError("Couldn't add user to the channel, continuing to next channel", "user_id", action.Context.UserID, "channel_id", channel.Id, "error", err.Error())
		return
	}

	// UserHasJoinedChannel does not fire when a plugin calls AddChannelMember —
	// Mattermost skips re-triggering the calling plugin's own hooks to prevent
	// infinite loops. Send the channel welcome ephemeral directly here instead.
	// UserHasJoinedChannel still handles external adds (admin or user self-join).
	welcomeKey := fmt.Sprintf("%s%s", welcomebotChannelWelcomeKey, channel.Id)
	data, appErr := p.API.KVGet(welcomeKey)
	if appErr != nil || data == nil {
		return
	}

	userID := action.Context.UserID
	post := &model.Post{
		UserId:    p.botUserID,
		ChannelId: channel.Id,
		Message:   string(data),
	}
	go func() {
		time.Sleep(p.getChannelWelcomeAutoJoinDelay())
		_ = p.API.SendEphemeralPost(userID, post)
	}()
}
